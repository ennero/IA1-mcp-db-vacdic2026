// Package auth valida encabezados Origin y tokens JWT HS256 según el contrato compartido de Robotín.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Role representa los roles permitidos del sistema Robotín.
type Role string

const (
	RoleCliente      Role = "cliente"
	RoleFarmaceutico Role = "farmaceutico"
	RoleGerente      Role = "gerente"
)

// DBUser devuelve el usuario de PostgreSQL asignado al rol.
func (r Role) DBUser() string {
	switch r {
	case RoleCliente:
		return "robotin_cliente"
	case RoleFarmaceutico:
		return "robotin_farmaceutico"
	case RoleGerente:
		return "robotin_gerente"
	default:
		return ""
	}
}

// Valid indica si el rol es uno de los tres roles reconocidos.
func (r Role) Valid() bool {
	switch r {
	case RoleCliente, RoleFarmaceutico, RoleGerente:
		return true
	default:
		return false
	}
}

// Claims modela los campos del JWT HS256 firmado por Robotín o por servicios internos.
type Claims struct {
	Rol        Role   `json:"rol"`
	UserID     string `json:"user_id"`
	ClienteID  *int64 `json:"cliente_id"`
	SucursalID *int64 `json:"sucursal_id"`
	Servicio   string `json:"servicio,omitempty"`
	jwt.RegisteredClaims
}

type contextKey string

const claimsContextKey contextKey = "robotin_jwt_claims"

// WithClaims adjunta los claims validados al contexto de la petición.
func WithClaims(ctx context.Context, claims *Claims) context.Context {
	return context.WithValue(ctx, claimsContextKey, claims)
}

// ClaimsFromContext recupera los claims JWT previamente validados.
func ClaimsFromContext(ctx context.Context) (*Claims, bool) {
	claims, ok := ctx.Value(claimsContextKey).(*Claims)
	return claims, ok && claims != nil
}

// Validator verifica el encabezado Origin y el JWT HS256 de cada solicitud HTTP.
type Validator struct {
	secret         []byte
	allowedOrigins map[string]struct{}
	logger         *slog.Logger
}

// NewValidator construye un validador JWT HS256 con la lista de orígenes permitidos.
func NewValidator(secret string, allowedOrigins []string, logger *slog.Logger) *Validator {
	origins := make(map[string]struct{}, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		trimmed := strings.TrimSpace(origin)
		if trimmed != "" {
			origins[strings.TrimRight(strings.ToLower(trimmed), "/")] = struct{}{}
		}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Validator{
		secret:         []byte(secret),
		allowedOrigins: origins,
		logger:         logger,
	}
}

// ParseToken valida la firma HS256, expiración (con 30s de holgura) y coherencia de claims por rol.
func (v *Validator) ParseToken(tokenString string) (*Claims, string, string) {
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(
		tokenString,
		claims,
		func(t *jwt.Token) (any, error) {
			return v.secret, nil
		},
		jwt.WithValidMethods([]string{"HS256"}),
		jwt.WithLeeway(30*time.Second),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, "token_expirado", "el token ha expirado"
		}
		return nil, "token_invalido", "token inválido"
	}
	if !token.Valid || !validateRoleClaims(claims) {
		return nil, "token_invalido", "claims de sesión inválidos"
	}
	return claims, "", ""
}

func validateRoleClaims(c *Claims) bool {
	if !c.Rol.Valid() || strings.TrimSpace(c.UserID) == "" {
		return false
	}

	switch c.Rol {
	case RoleCliente:
		return c.ClienteID != nil && *c.ClienteID > 0 && c.SucursalID == nil && c.Servicio == ""
	case RoleFarmaceutico:
		if c.ClienteID != nil {
			return false
		}
		if c.Servicio != "" {
			return c.Servicio == "medicina" && c.SucursalID == nil
		}
		return c.SucursalID != nil && *c.SucursalID > 0
	case RoleGerente:
		if c.ClienteID != nil || c.SucursalID != nil {
			return false
		}
		return c.Servicio == "" || c.Servicio == "marketing"
	default:
		return false
	}
}

// IsOriginAllowed valida el encabezado Origin cuando está presente en la solicitud.
func (v *Validator) IsOriginAllowed(origin string) bool {
	normalized := strings.TrimRight(strings.ToLower(strings.TrimSpace(origin)), "/")
	if normalized == "" {
		return true
	}
	_, ok := v.allowedOrigins[normalized]
	return ok
}

// Middleware exige Origin permitido (si viene) y Authorization: Bearer <jwt> válido antes de pasar al handler MCP.
func (v *Validator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && !v.IsOriginAllowed(origin) {
			writeJSONError(w, http.StatusForbidden, "origen_no_permitido", "origen no autorizado", false)
			return
		}

		tokenStr, ok := extractBearerToken(r.Header.Get("Authorization"))
		if !ok {
			writeJSONError(w, http.StatusUnauthorized, "token_ausente", "se requiere encabezado Authorization Bearer", true)
			return
		}

		claims, errCode, detail := v.ParseToken(tokenStr)
		if errCode != "" {
			writeJSONError(w, http.StatusUnauthorized, errCode, detail, true)
			return
		}

		v.logger.Info("solicitud autenticada",
			"metodo", r.Method,
			"ruta", r.URL.Path,
			"rol", string(claims.Rol),
			"user_id", claims.UserID,
		)

		ctx := WithClaims(r.Context(), claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func extractBearerToken(header string) (string, bool) {
	parts := strings.SplitN(strings.TrimSpace(header), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(parts[1])
	return token, token != ""
}

func writeJSONError(w http.ResponseWriter, status int, code, detail string, withAuthenticate bool) {
	if withAuthenticate {
		w.Header().Set("WWW-Authenticate", `Bearer realm="robotin"`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   code,
		"detalle": detail,
	})
}
