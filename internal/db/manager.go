// Package db administra los pools de conexión PostgreSQL por rol y ejecuta consultas de solo lectura acotadas.
package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/auth"
	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/config"
	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/sqlguard"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ViewSummary resume una vista o tabla visible para el usuario de base de datos del rol.
type ViewSummary struct {
	Nombre      string `json:"nombre"`
	Esquema     string `json:"esquema"`
	Tipo        string `json:"tipo"`
	Descripcion string `json:"descripcion"`
}

// ColumnInfo describe una columna de una vista o tabla.
type ColumnInfo struct {
	Nombre      string `json:"nombre"`
	Tipo        string `json:"tipo"`
	Nulable     bool   `json:"nulable"`
	Descripcion string `json:"descripcion,omitempty"`
}

// ViewDetails contiene el esquema completo y un ejemplo de consulta para una vista o tabla.
type ViewDetails struct {
	Nombre          string       `json:"nombre"`
	Esquema         string       `json:"esquema"`
	Tipo            string       `json:"tipo"`
	Descripcion     string       `json:"descripcion"`
	Columnas        []ColumnInfo `json:"columnas"`
	ConsultaEjemplo string       `json:"consulta_ejemplo"`
}

// QueryResult representa el resultado tabular de una consulta SELECT de solo lectura.
type QueryResult struct {
	Rol          string   `json:"rol"`
	UsuarioBD    string   `json:"usuario_bd"`
	Columnas     []string `json:"columnas"`
	Filas        [][]any  `json:"filas"`
	NumFilas     int      `json:"num_filas"`
	Truncado     bool     `json:"truncado"`
	Limite       int      `json:"limite"`
	SQLEjecutado string   `json:"sql_ejecutado"`
}

// ExplainResult contiene el plan de ejecución generado por EXPLAIN (sin ANALYZE).
type ExplainResult struct {
	Rol          string   `json:"rol"`
	UsuarioBD    string   `json:"usuario_bd"`
	Plan         []string `json:"plan"`
	SQLEjecutado string   `json:"sql_ejecutado"`
}

// Store define las operaciones de solo lectura sobre PostgreSQL usadas por el servidor MCP.
type Store interface {
	ListViews(ctx context.Context, role auth.Role) ([]ViewSummary, error)
	DescribeView(ctx context.Context, role auth.Role, name string) (ViewDetails, error)
	Query(ctx context.Context, role auth.Role, rawSQL string, limit int) (QueryResult, error)
	ExplainQuery(ctx context.Context, role auth.Role, rawSQL string) (ExplainResult, error)
	Ping(ctx context.Context) error
	Close()
}

// Manager mantiene un pool de conexiones independiente por cada rol de Robotín.
type Manager struct {
	pools        map[auth.Role]*pgxpool.Pool
	queryTimeout time.Duration
	defaultLimit int
	maxLimit     int
	logger       *slog.Logger
}

// NewManager inicializa los tres pools de conexión (robotin_cliente, robotin_farmaceutico y robotin_gerente).
func NewManager(ctx context.Context, cfg config.Config, logger *slog.Logger) (*Manager, error) {
	if logger == nil {
		logger = slog.Default()
	}

	rolePasswords := map[auth.Role]string{
		auth.RoleCliente:      cfg.ClientePassword,
		auth.RoleFarmaceutico: cfg.FarmaceuticoPassword,
		auth.RoleGerente:      cfg.GerentePassword,
	}

	pools := make(map[auth.Role]*pgxpool.Pool, len(rolePasswords))
	for role, pass := range rolePasswords {
		poolCfg, err := pgxpool.ParseConfig(cfg.DSN(role.DBUser(), pass))
		if err != nil {
			closePools(pools)
			return nil, fmt.Errorf("configuración de conexión inválida para %s", role)
		}
		poolCfg.MaxConns = 5
		poolCfg.MinConns = 1
		poolCfg.MaxConnIdleTime = 5 * time.Minute

		pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
		if err != nil {
			closePools(pools)
			return nil, fmt.Errorf("no se pudo crear el pool para %s", role)
		}
		pools[role] = pool
	}

	mgr := &Manager{
		pools:        pools,
		queryTimeout: cfg.QueryTimeout,
		defaultLimit: cfg.DefaultRowLimit,
		maxLimit:     cfg.MaxRowLimit,
		logger:       logger,
	}
	return mgr, nil
}

// Ping verifica que los tres pools respondan correctamente contra PostgreSQL.
func (m *Manager) Ping(ctx context.Context) error {
	for role, pool := range m.pools {
		pCtx, cancel := context.WithTimeout(ctx, m.queryTimeout)
		err := pool.Ping(pCtx)
		cancel()
		if err != nil {
			return fmt.Errorf("sin conexión a PostgreSQL para %s", role.DBUser())
		}
	}
	return nil
}

// Close libera todos los pools de PostgreSQL.
func (m *Manager) Close() {
	closePools(m.pools)
}

func closePools(pools map[auth.Role]*pgxpool.Pool) {
	for _, pool := range pools {
		if pool != nil {
			pool.Close()
		}
	}
}

func (m *Manager) poolForRole(role auth.Role) (*pgxpool.Pool, error) {
	pool, ok := m.pools[role]
	if !ok || pool == nil {
		return nil, fmt.Errorf("rol no soportado: %s", role)
	}
	return pool, nil
}

func (m *Manager) beginReadOnlyTx(ctx context.Context, role auth.Role) (pgx.Tx, context.CancelFunc, error) {
	pool, err := m.poolForRole(role)
	if err != nil {
		return nil, nil, err
	}

	qCtx, cancel := context.WithTimeout(ctx, m.queryTimeout)
	tx, err := pool.BeginTx(qCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		cancel()
		return nil, nil, m.sanitizeError(err)
	}

	timeoutStmt := fmt.Sprintf("SET LOCAL statement_timeout = '%dms'", m.queryTimeout.Milliseconds())
	if _, err := tx.Exec(qCtx, timeoutStmt); err != nil {
		_ = tx.Rollback(context.Background())
		cancel()
		return nil, nil, m.sanitizeError(err)
	}

	return tx, cancel, nil
}

// ListViews consulta dinámicamente en PostgreSQL qué tablas y vistas puede leer el rol actual.
func (m *Manager) ListViews(ctx context.Context, role auth.Role) ([]ViewSummary, error) {
	tx, cancel, err := m.beginReadOnlyTx(ctx, role)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer tx.Rollback(context.Background())

	const q = `
		SELECT
			c.relname AS nombre,
			n.nspname AS esquema,
			CASE c.relkind
				WHEN 'v' THEN 'vista'
				WHEN 'm' THEN 'vista materializada'
				ELSE 'tabla'
			END AS tipo,
			COALESCE(pg_catalog.obj_description(c.oid, 'pg_class'), '') AS descripcion
		FROM pg_catalog.pg_class AS c
		JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
		WHERE n.nspname = 'farmacia'
			AND c.relkind IN ('v', 'm', 'r')
			AND pg_catalog.has_table_privilege(current_user, c.oid, 'SELECT')
		ORDER BY CASE WHEN c.relkind = 'v' THEN 0 ELSE 1 END, c.relname
	`

	rows, err := tx.Query(ctx, q)
	if err != nil {
		return nil, m.sanitizeError(err)
	}
	defer rows.Close()

	var result []ViewSummary
	for rows.Next() {
		var item ViewSummary
		if err := rows.Scan(&item.Nombre, &item.Esquema, &item.Tipo, &item.Descripcion); err != nil {
			return nil, m.sanitizeError(err)
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, m.sanitizeError(err)
	}

	return result, nil
}

// DescribeView obtiene las columnas, tipos y descripción de una vista o tabla accesible al rol.
func (m *Manager) DescribeView(ctx context.Context, role auth.Role, name string) (ViewDetails, error) {
	viewName, err := sqlguard.ValidateViewName(name)
	if err != nil {
		return ViewDetails{}, err
	}

	tx, cancel, err := m.beginReadOnlyTx(ctx, role)
	if err != nil {
		return ViewDetails{}, err
	}
	defer cancel()
	defer tx.Rollback(context.Background())

	const metaQ = `
		SELECT
			c.oid,
			c.relname,
			n.nspname,
			CASE c.relkind
				WHEN 'v' THEN 'vista'
				WHEN 'm' THEN 'vista materializada'
				ELSE 'tabla'
			END,
			COALESCE(pg_catalog.obj_description(c.oid, 'pg_class'), '')
		FROM pg_catalog.pg_class AS c
		JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
		WHERE n.nspname = 'farmacia'
			AND c.relname = $1
			AND c.relkind IN ('v', 'm', 'r')
			AND pg_catalog.has_table_privilege(current_user, c.oid, 'SELECT')
	`

	var oid uint32
	details := ViewDetails{
		ConsultaEjemplo: fmt.Sprintf("SELECT * FROM farmacia.%s LIMIT 10", viewName),
	}
	err = tx.QueryRow(ctx, metaQ, viewName).Scan(
		&oid,
		&details.Nombre,
		&details.Esquema,
		&details.Tipo,
		&details.Descripcion,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ViewDetails{}, fmt.Errorf("la vista o tabla %q no existe o no es accesible para el rol %s", viewName, role)
		}
		return ViewDetails{}, m.sanitizeError(err)
	}

	const colsQ = `
		SELECT
			a.attname AS nombre,
			pg_catalog.format_type(a.atttypid, a.atttypmod) AS tipo,
			NOT a.attnotnull AS nulable,
			COALESCE(pg_catalog.col_description(a.attrelid, a.attnum), '') AS descripcion
		FROM pg_catalog.pg_attribute AS a
		WHERE a.attrelid = $1
			AND a.attnum > 0
			AND NOT a.attisdropped
		ORDER BY a.attnum
	`

	rows, err := tx.Query(ctx, colsQ, oid)
	if err != nil {
		return ViewDetails{}, m.sanitizeError(err)
	}
	defer rows.Close()

	for rows.Next() {
		var col ColumnInfo
		if err := rows.Scan(&col.Nombre, &col.Tipo, &col.Nulable, &col.Descripcion); err != nil {
			return ViewDetails{}, m.sanitizeError(err)
		}
		details.Columnas = append(details.Columnas, col)
	}
	if err := rows.Err(); err != nil {
		return ViewDetails{}, m.sanitizeError(err)
	}

	return details, nil
}

// Query valida una sentencia SELECT única y la ejecuta en una transacción ReadOnly acotada en tiempo y filas.
func (m *Manager) Query(ctx context.Context, role auth.Role, rawSQL string, limit int) (QueryResult, error) {
	cleanSQL, err := sqlguard.ValidateSelect(rawSQL)
	if err != nil {
		return QueryResult{}, err
	}
	effectiveLimit, err := sqlguard.ValidateLimit(limit, m.defaultLimit, m.maxLimit)
	if err != nil {
		return QueryResult{}, err
	}

	tx, cancel, err := m.beginReadOnlyTx(ctx, role)
	if err != nil {
		return QueryResult{}, err
	}
	defer cancel()
	defer tx.Rollback(context.Background())

	wrappedSQL := fmt.Sprintf("SELECT * FROM (%s) AS _mcp_consulta LIMIT $1", cleanSQL)
	rows, err := tx.Query(ctx, wrappedSQL, effectiveLimit+1)
	if err != nil {
		return QueryResult{}, m.sanitizeError(err)
	}
	defer rows.Close()

	fields := rows.FieldDescriptions()
	columns := make([]string, len(fields))
	for i, fd := range fields {
		columns[i] = fd.Name
	}

	var resultRows [][]any
	truncated := false
	for rows.Next() {
		if len(resultRows) >= effectiveLimit {
			truncated = true
			break
		}
		vals, err := rows.Values()
		if err != nil {
			return QueryResult{}, m.sanitizeError(err)
		}
		formatted := make([]any, len(vals))
		for i, v := range vals {
			formatted[i] = normalizeValue(v)
		}
		resultRows = append(resultRows, formatted)
	}
	if err := rows.Err(); err != nil {
		return QueryResult{}, m.sanitizeError(err)
	}

	return QueryResult{
		Rol:          string(role),
		UsuarioBD:    role.DBUser(),
		Columnas:     columns,
		Filas:        resultRows,
		NumFilas:     len(resultRows),
		Truncado:     truncated,
		Limite:       effectiveLimit,
		SQLEjecutado: cleanSQL,
	}, nil
}

// ExplainQuery obtiene el plan de ejecución (EXPLAIN sin ANALYZE) únicamente para el rol gerente.
func (m *Manager) ExplainQuery(ctx context.Context, role auth.Role, rawSQL string) (ExplainResult, error) {
	if role != auth.RoleGerente {
		return ExplainResult{}, errors.New("solo el rol gerente puede ejecutar explicar_consulta")
	}
	cleanSQL, err := sqlguard.ValidateSelect(rawSQL)
	if err != nil {
		return ExplainResult{}, err
	}

	tx, cancel, err := m.beginReadOnlyTx(ctx, role)
	if err != nil {
		return ExplainResult{}, err
	}
	defer cancel()
	defer tx.Rollback(context.Background())

	explainSQL := "EXPLAIN (FORMAT TEXT) " + cleanSQL
	rows, err := tx.Query(ctx, explainSQL)
	if err != nil {
		return ExplainResult{}, m.sanitizeError(err)
	}
	defer rows.Close()

	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return ExplainResult{}, m.sanitizeError(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		return ExplainResult{}, m.sanitizeError(err)
	}

	return ExplainResult{
		Rol:          string(role),
		UsuarioBD:    role.DBUser(),
		Plan:         plan,
		SQLEjecutado: explainSQL,
	}, nil
}

func (m *Manager) sanitizeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("la consulta superó el tiempo máximo permitido (%s)", m.queryTimeout)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "42501":
			return fmt.Errorf("permiso denegado por PostgreSQL: %s", pgErr.Message)
		case "42P01":
			return fmt.Errorf("vista o tabla no encontrada: %s", pgErr.Message)
		case "42703":
			return fmt.Errorf("columna no encontrada: %s", pgErr.Message)
		case "57014":
			return fmt.Errorf("consulta cancelada por exceder el tiempo máximo (%s)", m.queryTimeout)
		case "25006":
			return errors.New("operación rechazada: la transacción es de solo lectura")
		default:
			return fmt.Errorf("error SQL (%s): %s", pgErr.Code, pgErr.Message)
		}
	}

	m.logger.Error("error interno de base de datos", "detalle", err.Error())
	return errors.New("no fue posible completar la consulta contra PostgreSQL")
}

func normalizeValue(v any) any {
	switch val := v.(type) {
	case nil:
		return nil
	case pgtype.Numeric:
		if !val.Valid {
			return nil
		}
		return formatNumeric(val)
	case pgtype.Date:
		if !val.Valid {
			return nil
		}
		return val.Time.Format("2006-01-02")
	case time.Time:
		if val.Hour() == 0 && val.Minute() == 0 && val.Second() == 0 && val.Nanosecond() == 0 {
			return val.Format("2006-01-02")
		}
		return val.Format(time.RFC3339)
	case [16]byte:
		return fmt.Sprintf("%x-%x-%x-%x-%x", val[0:4], val[4:6], val[6:8], val[8:10], val[10:16])
	case []byte:
		return string(val)
	default:
		return val
	}
}

func formatNumeric(n pgtype.Numeric) json.Number {
	if n.NaN || n.InfinityModifier != pgtype.Finite || n.Int == nil {
		return json.Number("0")
	}
	if n.Exp >= 0 {
		factor := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n.Exp)), nil)
		scaled := new(big.Int).Mul(n.Int, factor)
		return json.Number(scaled.String())
	}

	neg := n.Int.Sign() < 0
	abs := new(big.Int).Abs(n.Int).String()
	scale := int(-n.Exp)
	if len(abs) <= scale {
		abs = strings.Repeat("0", scale-len(abs)+1) + abs
	}
	split := len(abs) - scale
	formatted := abs[:split] + "." + abs[split:]
	if neg {
		formatted = "-" + formatted
	}
	return json.Number(formatted)
}
