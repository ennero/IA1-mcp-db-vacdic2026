package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/auth"
	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/db"
	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testJWTSecret = "secreto-pruebas-mcp-streamable-http-32"

type fakeStore struct {
	lastExplainRole auth.Role
}

func (f *fakeStore) ListViews(_ context.Context, role auth.Role) ([]db.ViewSummary, error) {
	if role == auth.RoleCliente {
		return []db.ViewSummary{{
			Nombre:      "v_catalogo_publico",
			Esquema:     "farmacia",
			Tipo:        "vista",
			Descripcion: "Catálogo público",
		}}, nil
	}
	return []db.ViewSummary{
		{Nombre: "v_catalogo_publico", Esquema: "farmacia", Tipo: "vista", Descripcion: "Catálogo público"},
		{Nombre: "v_ventas", Esquema: "farmacia", Tipo: "vista", Descripcion: "Ventas"},
	}, nil
}

func (f *fakeStore) DescribeView(_ context.Context, role auth.Role, name string) (db.ViewDetails, error) {
	if role == auth.RoleCliente && name != "v_catalogo_publico" {
		return db.ViewDetails{}, errors.New("vista no accesible para cliente")
	}
	return db.ViewDetails{
		Nombre:          name,
		Esquema:         "farmacia",
		Tipo:            "vista",
		Descripcion:     "Vista de prueba",
		ConsultaEjemplo: "SELECT * FROM farmacia." + name + " LIMIT 10",
		Columnas: []db.ColumnInfo{
			{Nombre: "nombre", Tipo: "text", Nulable: false},
			{Nombre: "precio_venta", Tipo: "numeric(10,2)", Nulable: false},
		},
	}, nil
}

func (f *fakeStore) Query(_ context.Context, role auth.Role, rawSQL string, limit int) (db.QueryResult, error) {
	if limit == 0 {
		limit = 100
	}
	return db.QueryResult{
		Rol:          string(role),
		UsuarioBD:    role.DBUser(),
		Columnas:     []string{"nombre", "precio_venta"},
		Filas:        [][]any{{"Aspirina", "28.00"}},
		NumFilas:     1,
		Truncado:     false,
		Limite:       limit,
		SQLEjecutado: rawSQL,
	}, nil
}

func (f *fakeStore) ExplainQuery(_ context.Context, role auth.Role, rawSQL string) (db.ExplainResult, error) {
	f.lastExplainRole = role
	return db.ExplainResult{
		Rol:          string(role),
		UsuarioBD:    role.DBUser(),
		Plan:         []string{"Seq Scan on venta"},
		SQLEjecutado: "EXPLAIN (FORMAT TEXT) " + rawSQL,
	}, nil
}

func (f *fakeStore) Ping(context.Context) error { return nil }
func (f *fakeStore) Close()                     {}

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (b *bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

func signRoleToken(t *testing.T, role auth.Role) string {
	t.Helper()
	id := int64(15)
	claims := auth.Claims{
		Rol:    role,
		UserID: "u-test",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(10 * time.Minute)),
		},
	}
	if role == auth.RoleCliente {
		claims.ClienteID = &id
	} else if role == auth.RoleFarmaceutico {
		claims.SucursalID = &id
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, err := tok.SignedString([]byte(testJWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func connectMCPClient(t *testing.T, endpoint, token string) (*mcp.ClientSession, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	httpClient := &http.Client{
		Transport: &bearerTransport{
			base:  http.DefaultTransport,
			token: token,
		},
	}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("error conectando cliente MCP: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, ctx
}

func TestStreamableHTTPRejectsMissingAndInvalidToken(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	validator := auth.NewValidator(testJWTSecret, nil, logger)
	bundle := NewBundle(&fakeStore{}, validator, logger)
	ts := httptest.NewServer(bundle.Handler())
	t.Cleanup(ts.Close)

	// Sin token -> 401
	resp, err := http.Post(ts.URL, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sin token esperado 401, obtenido %d", resp.StatusCode)
	}

	// Token alterado -> 401
	req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	req.Header.Set("Authorization", "Bearer invalid.jwt.token")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("token alterado esperado 401, obtenido %d", resp2.StatusCode)
	}
}

func TestRoleCapabilitiesAndExecution(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	validator := auth.NewValidator(testJWTSecret, nil, logger)
	store := &fakeStore{}
	bundle := NewBundle(store, validator, logger)
	ts := httptest.NewServer(bundle.Handler())
	t.Cleanup(ts.Close)

	// 1. Cliente: 3 tools, 2 resources (1 estático + 1 plantilla), 1 prompt
	clienteSession, ctx := connectMCPClient(t, ts.URL, signRoleToken(t, auth.RoleCliente))
	toolsCli, err := clienteSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cliToolNames []string
	for _, tool := range toolsCli.Tools {
		cliToolNames = append(cliToolNames, tool.Name)
	}
	if len(cliToolNames) != 3 || slices.Contains(cliToolNames, "explicar_consulta") {
		t.Fatalf("cliente debe tener exactamente 3 tools sin explicar_consulta, tiene: %v", cliToolNames)
	}

	// Llamar listar_vistas
	callRes, err := clienteSession.CallTool(ctx, &mcp.CallToolParams{Name: "listar_vistas"})
	if err != nil || callRes.IsError {
		t.Fatalf("fallo listar_vistas: err=%v res=%+v", err, callRes)
	}
	rawSC, _ := json.Marshal(callRes.StructuredContent)
	if !strings.Contains(string(rawSC), "v_catalogo_publico") {
		t.Fatalf("respuesta inesperada de listar_vistas: %s", string(rawSC))
	}

	// Leer recurso estático y plantilla
	resList, err := clienteSession.ListResources(ctx, nil)
	if err != nil || len(resList.Resources) != 1 || resList.Resources[0].URI != "bd://vistas" {
		t.Fatalf("resources inesperados: %+v (%v)", resList, err)
	}
	tplList, err := clienteSession.ListResourceTemplates(ctx, nil)
	if err != nil || len(tplList.ResourceTemplates) != 1 || tplList.ResourceTemplates[0].URITemplate != "bd://vistas/{nombre}" {
		t.Fatalf("resource templates inesperados: %+v (%v)", tplList, err)
	}
	readRes, err := clienteSession.ReadResource(ctx, &mcp.ReadResourceParams{URI: "bd://vistas/v_catalogo_publico"})
	if err != nil || len(readRes.Contents) == 0 || !strings.Contains(readRes.Contents[0].Text, "precio_venta") {
		t.Fatalf("fallo ReadResource plantilla: %+v (%v)", readRes, err)
	}

	// Leer prompt pregunta_a_sql
	promptRes, err := clienteSession.GetPrompt(ctx, &mcp.GetPromptParams{
		Name:      "pregunta_a_sql",
		Arguments: map[string]string{"pregunta": "¿Cuánto cuesta la Aspirina?"},
	})
	if err != nil || len(promptRes.Messages) == 0 {
		t.Fatalf("fallo GetPrompt: %+v (%v)", promptRes, err)
	}

	// 2. Farmacéutico: 3 tools
	farmSession, ctxF := connectMCPClient(t, ts.URL, signRoleToken(t, auth.RoleFarmaceutico))
	toolsFarm, err := farmSession.ListTools(ctxF, nil)
	if err != nil || len(toolsFarm.Tools) != 3 {
		t.Fatalf("farmacéutico debe tener 3 tools, obtuvo %d (%v)", len(toolsFarm.Tools), err)
	}

	// 3. Gerente: 4 tools incluyendo explicar_consulta
	gerenteSession, ctxG := connectMCPClient(t, ts.URL, signRoleToken(t, auth.RoleGerente))
	toolsGer, err := gerenteSession.ListTools(ctxG, nil)
	if err != nil || len(toolsGer.Tools) != 4 {
		t.Fatalf("gerente debe tener 4 tools, obtuvo %d (%v)", len(toolsGer.Tools), err)
	}
	expRes, err := gerenteSession.CallTool(ctxG, &mcp.CallToolParams{
		Name:      "explicar_consulta",
		Arguments: map[string]any{"sql": "SELECT * FROM farmacia.v_ventas LIMIT 5"},
	})
	if err != nil || expRes.IsError || store.lastExplainRole != auth.RoleGerente {
		t.Fatalf("fallo explicar_consulta: err=%v res=%+v", err, expRes)
	}
}
