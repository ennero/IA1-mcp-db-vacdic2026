package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testSecret = "secreto-de-pruebas-unitarias-32-chars-min"

func int64Ptr(v int64) *int64 { return &v }

func signTestToken(t *testing.T, secret string, claims Claims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("error firmando token de prueba: %v", err)
	}
	return signed
}

func makeAlgNoneToken(t *testing.T, claims Claims) string {
	t.Helper()
	h, _ := json.Marshal(map[string]string{"alg": "none", "typ": "JWT"})
	p, _ := json.Marshal(claims)
	return base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p) + "."
}

func TestMiddlewareAuthCases(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	validator := NewValidator(testSecret, []string{"http://localhost:6274"}, logger)

	okHandler := validator.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := ClaimsFromContext(r.Context())
		if !ok {
			t.Fatal("se esperaban claims en el contexto")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(string(c.Rol)))
	}))

	validClientToken := signTestToken(t, testSecret, Claims{
		Rol:       RoleCliente,
		UserID:    "12",
		ClienteID: int64Ptr(15),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(5 * time.Minute)),
		},
	})

	alteredToken := validClientToken[:len(validClientToken)-2] + "aa"
	wrongSecretToken := signTestToken(t, "otro-secreto-completamente-distinto-32-chars", Claims{
		Rol:       RoleCliente,
		UserID:    "12",
		ClienteID: int64Ptr(15),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(5 * time.Minute)),
		},
	})
	expiredToken := signTestToken(t, testSecret, Claims{
		Rol:       RoleGerente,
		UserID:    "1",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-2 * time.Minute)),
		},
	})
	leewayToken := signTestToken(t, testSecret, Claims{
		Rol:       RoleGerente,
		UserID:    "1",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-10 * time.Second)),
		},
	})
	algNoneToken := makeAlgNoneToken(t, Claims{
		Rol:       RoleGerente,
		UserID:    "1",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(5 * time.Minute)),
		},
	})
	missingClienteID := signTestToken(t, testSecret, Claims{
		Rol:    RoleCliente,
		UserID: "12",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(5 * time.Minute)),
		},
	})
	missingSucursalID := signTestToken(t, testSecret, Claims{
		Rol:    RoleFarmaceutico,
		UserID: "3",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(5 * time.Minute)),
		},
	})
	serviceMedicina := signTestToken(t, testSecret, Claims{
		Rol:      RoleFarmaceutico,
		UserID:   "svc:medicina",
		Servicio: "medicina",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(5 * time.Minute)),
		},
	})

	cases := []struct {
		name       string
		origin     string
		authHeader string
		wantStatus int
		wantCode   string
	}{
		{"sin_header_authorization", "", "", http.StatusUnauthorized, "token_ausente"},
		{"esquema_no_bearer", "", "Basic dXNlcjpwYXNz", http.StatusUnauthorized, "token_ausente"},
		{"firma_alterada", "", "Bearer " + alteredToken, http.StatusUnauthorized, "token_invalido"},
		{"otro_secreto", "", "Bearer " + wrongSecretToken, http.StatusUnauthorized, "token_invalido"},
		{"token_expirado", "", "Bearer " + expiredToken, http.StatusUnauthorized, "token_expirado"},
		{"alg_none", "", "Bearer " + algNoneToken, http.StatusUnauthorized, "token_invalido"},
		{"cliente_sin_cliente_id", "", "Bearer " + missingClienteID, http.StatusUnauthorized, "token_invalido"},
		{"farmaceutico_sin_sucursal_id", "", "Bearer " + missingSucursalID, http.StatusUnauthorized, "token_invalido"},
		{"origin_no_permitido", "https://evil.example", "Bearer " + validClientToken, http.StatusForbidden, "origen_no_permitido"},
		{"origin_permitido", "HTTP://LOCALHOST:6274/", "Bearer " + validClientToken, http.StatusOK, ""},
		{"holgura_30s", "", "Bearer " + leewayToken, http.StatusOK, ""},
		{"servicio_medicina_sin_sucursal", "", "Bearer " + serviceMedicina, http.StatusOK, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			rec := httptest.NewRecorder()
			okHandler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status esperado %d, obtenido %d (body: %s)", tc.wantStatus, rec.Code, rec.Body.String())
			}
			if tc.wantStatus == http.StatusUnauthorized {
				if rec.Header().Get("WWW-Authenticate") == "" {
					t.Fatal("respuesta 401 debe incluir WWW-Authenticate")
				}
			}
			if tc.wantCode != "" {
				var body map[string]string
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("respuesta de error debe ser JSON válido: %v", err)
				}
				if body["error"] != tc.wantCode {
					t.Fatalf("código esperado %q, obtenido %q", tc.wantCode, body["error"])
				}
			}
		})
	}

	if strings.Contains(logBuf.String(), validClientToken) {
		t.Fatal("los logs nunca deben exponer el token JWT")
	}
}
