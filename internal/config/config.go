// Package config carga y valida la configuración del servidor MCP de base de datos desde variables de entorno.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPort            = "8004"
	defaultDBHost          = "localhost"
	defaultDBPort          = 5433
	defaultDBName          = "farmacia"
	defaultDBSSLMode       = "disable"
	defaultQueryTimeoutMs  = 5000
	defaultRowLimit        = 100
	maxAllowedRowLimit     = 500
	minJWTSecretByteLength = 32
)

// Config contiene los parámetros operativos del servidor MCP y las conexiones por rol.
type Config struct {
	Port                 string
	JWTSecret            string
	AllowedOrigins       []string
	DBHost               string
	DBPort               int
	DBName               string
	DBSSLMode            string
	ClientePassword      string
	FarmaceuticoPassword string
	GerentePassword      string
	QueryTimeout         time.Duration
	DefaultRowLimit      int
	MaxRowLimit          int
}

// LoadFromEnv carga variables desde un archivo .env opcional (sin sobrescribir el entorno) y valida Config.
func LoadFromEnv(dotenvPath string) (Config, error) {
	if dotenvPath != "" {
		if err := loadDotEnvIfExists(dotenvPath); err != nil {
			return Config{}, err
		}
	}

	port := envOrDefault("MCP_PORT", defaultPort)
	if _, err := strconv.Atoi(port); err != nil {
		return Config{}, fmt.Errorf("MCP_PORT inválido: %w", err)
	}

	jwtSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if len(jwtSecret) < minJWTSecretByteLength {
		return Config{}, fmt.Errorf("JWT_SECRET debe definirse con al menos %d caracteres", minJWTSecretByteLength)
	}

	dbPort, err := parsePositiveIntEnv("FARMACIA_DB_PORT", defaultDBPort)
	if err != nil {
		return Config{}, err
	}
	timeoutMs, err := parsePositiveIntEnv("DB_QUERY_TIMEOUT_MS", defaultQueryTimeoutMs)
	if err != nil {
		return Config{}, err
	}
	defaultLimit, err := parsePositiveIntEnv("DB_DEFAULT_ROW_LIMIT", defaultRowLimit)
	if err != nil {
		return Config{}, err
	}
	maxLimit, err := parsePositiveIntEnv("DB_MAX_ROW_LIMIT", maxAllowedRowLimit)
	if err != nil {
		return Config{}, err
	}
	if defaultLimit > maxLimit {
		return Config{}, fmt.Errorf("DB_DEFAULT_ROW_LIMIT (%d) no puede superar DB_MAX_ROW_LIMIT (%d)", defaultLimit, maxLimit)
	}

	clientePass := os.Getenv("ROBOTIN_CLIENTE_PASSWORD")
	farmPass := os.Getenv("ROBOTIN_FARMACEUTICO_PASSWORD")
	gerentePass := os.Getenv("ROBOTIN_GERENTE_PASSWORD")
	if clientePass == "" || farmPass == "" || gerentePass == "" {
		return Config{}, errors.New("debe definir ROBOTIN_CLIENTE_PASSWORD, ROBOTIN_FARMACEUTICO_PASSWORD y ROBOTIN_GERENTE_PASSWORD")
	}

	return Config{
		Port:                 port,
		JWTSecret:            jwtSecret,
		AllowedOrigins:       parseCSV(os.Getenv("ORIGINS_PERMITIDOS")),
		DBHost:               envOrDefault("FARMACIA_DB_HOST", defaultDBHost),
		DBPort:               dbPort,
		DBName:               envOrDefault("FARMACIA_DB_NAME", defaultDBName),
		DBSSLMode:            envOrDefault("FARMACIA_DB_SSLMODE", defaultDBSSLMode),
		ClientePassword:      clientePass,
		FarmaceuticoPassword: farmPass,
		GerentePassword:      gerentePass,
		QueryTimeout:         time.Duration(timeoutMs) * time.Millisecond,
		DefaultRowLimit:      defaultLimit,
		MaxRowLimit:          maxLimit,
	}, nil
}

// DSN construye la cadena de conexión PostgreSQL para el usuario indicado sin exponerla en logs ni errores.
func (c Config) DSN(dbUser, password string) string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(dbUser, password),
		Host:   fmt.Sprintf("%s:%d", c.DBHost, c.DBPort),
		Path:   "/" + c.DBName,
	}
	q := u.Query()
	q.Set("sslmode", c.DBSSLMode)
	u.RawQuery = q.Encode()
	return u.String()
}

func envOrDefault(key, fallback string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	return fallback
}

func parsePositiveIntEnv(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	val, err := strconv.Atoi(raw)
	if err != nil || val <= 0 {
		return 0, fmt.Errorf("%s debe ser un entero positivo", key)
	}
	return val, nil
}

func parseCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func loadDotEnvIfExists(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("no se pudo abrir %s: %w", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		val = strings.Trim(val, `"'`)
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}
