// Package sqlguard valida consultas SQL de solo lectura y nombres de vistas antes de enviarlas a PostgreSQL.
package sqlguard

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var forbiddenKeywords = map[string]struct{}{
	"INSERT": {}, "UPDATE": {}, "DELETE": {}, "MERGE": {}, "UPSERT": {},
	"DROP": {}, "ALTER": {}, "CREATE": {}, "TRUNCATE": {}, "REPLACE": {},
	"GRANT": {}, "REVOKE": {}, "COPY": {}, "CALL": {}, "DO": {},
	"EXECUTE": {}, "EXEC": {}, "PREPARE": {}, "DEALLOCATE": {},
	"BEGIN": {}, "START": {}, "COMMIT": {}, "ROLLBACK": {}, "SAVEPOINT": {}, "RELEASE": {},
	"SET": {}, "RESET": {}, "LOCK": {}, "VACUUM": {}, "ANALYZE": {},
	"CLUSTER": {}, "REINDEX": {}, "REFRESH": {}, "COMMENT": {}, "SECURITY": {},
	"DISCARD": {}, "LISTEN": {}, "NOTIFY": {}, "UNLISTEN": {}, "LOAD": {},
	"IMPORT": {}, "EXPORT": {}, "EXPLAIN": {}, "SHOW": {}, "INTO": {},
}

var forbiddenFunctions = map[string]struct{}{
	"PG_SLEEP": {}, "PG_TERMINATE_BACKEND": {}, "PG_CANCEL_BACKEND": {},
	"PG_READ_FILE": {}, "PG_READ_BINARY_FILE": {}, "PG_LS_DIR": {},
	"PG_STAT_FILE": {}, "LO_IMPORT": {}, "LO_EXPORT": {},
	"DBLINK": {}, "DBLINK_EXEC": {}, "QUERY_TO_XML": {},
}

var identifierPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// ValidateSelect garantiza que rawSQL sea una única sentencia SELECT (o WITH ... SELECT) sin mutaciones.
func ValidateSelect(rawSQL string) (string, error) {
	trimmed := strings.TrimSpace(rawSQL)
	if trimmed == "" {
		return "", errors.New("la consulta SQL no puede estar vacía")
	}

	keywords, cleaned, err := scanSQL(trimmed)
	if err != nil {
		return "", err
	}
	if len(keywords) == 0 {
		return "", errors.New("la consulta SQL no contiene instrucciones ejecutables")
	}

	first := keywords[0]
	if first != "SELECT" && first != "WITH" {
		return "", fmt.Errorf("solo se permiten consultas SELECT o WITH ... SELECT (se recibió %s)", first)
	}

	hasSelect := first == "SELECT"
	for _, kw := range keywords {
		if kw == "SELECT" {
			hasSelect = true
		}
		if _, blocked := forbiddenKeywords[kw]; blocked {
			return "", fmt.Errorf("palabra clave no permitida en modo de solo lectura: %s", kw)
		}
		if _, blockedFn := forbiddenFunctions[kw]; blockedFn {
			return "", fmt.Errorf("función administrativa o riesgosa no permitida: %s", kw)
		}
	}
	if !hasSelect {
		return "", errors.New("la sentencia WITH debe finalizar con un SELECT")
	}

	return cleaned, nil
}

// ValidateLimit valida el límite de filas aplicando el valor por defecto y el tope máximo.
func ValidateLimit(limit, defaultLimit, maxLimit int) (int, error) {
	if limit == 0 {
		return defaultLimit, nil
	}
	if limit < 0 || limit > maxLimit {
		return 0, fmt.Errorf("el límite de filas debe estar entre 1 y %d", maxLimit)
	}
	return limit, nil
}

// ValidateViewName normaliza y valida el identificador de una vista o tabla dentro del esquema farmacia.
func ValidateViewName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", errors.New("el nombre de la vista o tabla no puede estar vacío")
	}

	if strings.Contains(trimmed, ".") {
		parts := strings.Split(trimmed, ".")
		if len(parts) != 2 || !strings.EqualFold(parts[0], "farmacia") {
			return "", errors.New("solo se permiten vistas o tablas del esquema farmacia")
		}
		trimmed = parts[1]
	}

	if !identifierPattern.MatchString(trimmed) {
		return "", errors.New("nombre de vista o tabla inválido")
	}
	return strings.ToLower(trimmed), nil
}

// scanSQL tokeniza la consulta respetando cadenas, identificadores entrecomillados y comentarios,
// rechaza múltiples sentencias separadas por ';' y devuelve las palabras clave en mayúsculas.
func scanSQL(sql string) ([]string, string, error) {
	var keywords []string
	var out strings.Builder
	n := len(sql)
	i := 0
	sawSemicolon := false

	for i < n {
		ch := sql[i]

		// Comentario de línea --
		if ch == '-' && i+1 < n && sql[i+1] == '-' {
			i += 2
			for i < n && sql[i] != '\n' {
				i++
			}
			out.WriteByte(' ')
			continue
		}

		// Comentario de bloque /* ... */ (soporta anidamiento de PostgreSQL)
		if ch == '/' && i+1 < n && sql[i+1] == '*' {
			depth := 1
			i += 2
			for i < n && depth > 0 {
				if sql[i] == '/' && i+1 < n && sql[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if sql[i] == '*' && i+1 < n && sql[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			if depth > 0 {
				return nil, "", errors.New("comentario de bloque sin cerrar")
			}
			out.WriteByte(' ')
			continue
		}

		// Cadena literal '...'
		if ch == '\'' {
			if sawSemicolon {
				return nil, "", errors.New("solo se permite una sentencia SQL por llamada")
			}
			start := i
			i++
			closed := false
			for i < n {
				if sql[i] == '\'' {
					if i+1 < n && sql[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, "", errors.New("cadena literal sin cerrar")
			}
			out.WriteString(sql[start:i])
			continue
		}

		// Identificador entrecomillado "..."
		if ch == '"' {
			if sawSemicolon {
				return nil, "", errors.New("solo se permite una sentencia SQL por llamada")
			}
			start := i
			i++
			closed := false
			for i < n {
				if sql[i] == '"' {
					if i+1 < n && sql[i+1] == '"' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, "", errors.New("identificador entrecomillado sin cerrar")
			}
			out.WriteString(sql[start:i])
			continue
		}

		// Bloque dollar-quoting $$...$$ no permitido en consultas simples de lectura
		if ch == '$' {
			return nil, "", errors.New("no se permiten bloques o parámetros con '$' en la consulta")
		}

		// Punto y coma: solo se permite al final como terminador opcional
		if ch == ';' {
			sawSemicolon = true
			i++
			continue
		}

		if sawSemicolon && !unicode.IsSpace(rune(ch)) {
			return nil, "", errors.New("solo se permite una sentencia SQL por llamada")
		}

		// Palabra clave o identificador sin comillas
		if isWordStart(ch) {
			start := i
			i++
			for i < n && isWordPart(sql[i]) {
				i++
			}
			word := sql[start:i]
			keywords = append(keywords, strings.ToUpper(word))
			out.WriteString(word)
			continue
		}

		out.WriteByte(ch)
		i++
	}

	cleaned := strings.TrimSpace(out.String())
	return keywords, cleaned, nil
}

func isWordStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isWordPart(b byte) bool {
	return isWordStart(b) || (b >= '0' && b <= '9')
}
