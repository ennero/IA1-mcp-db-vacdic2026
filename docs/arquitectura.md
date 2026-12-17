# Arquitectura del MCP de base de datos

Este documento describe el flujo de una petición, las fronteras de seguridad y la organización del servidor. El proyecto entrega únicamente la tarjeta de base de datos de Robotín; no implementa el agente ni otras tarjetas.

## Flujo de una petición

```mermaid
sequenceDiagram
  participant C as Cliente MCP / Inspector
  participant H as HTTP /mcp
  participant A as Middleware JWT y Origin
  participant M as Servidor MCP del rol
  participant P as Pool pgx del rol
  participant DB as PostgreSQL

  C->>H: Streamable HTTP + Authorization Bearer
  H->>A: Petición recibida
  A->>A: Verifica JWT HS256, expiración y Origin si viene
  A->>M: Adjunta los claims validados al contexto
  M->>P: Selecciona el pool según el rol del token
  P->>DB: Ejecuta la operación con usuario PostgreSQL de mínimos privilegios
  DB-->>P: Resultado autorizado por PostgreSQL
  P-->>M: Filas, metadatos o error
  M-->>C: Resultado MCP
```

`GET /healthz` comprueba la conectividad con PostgreSQL y devuelve el estado del servicio. `/mcp` es el endpoint MCP; las llamadas a MCP siempre requieren un JWT Bearer válido.

## Fronteras de autorización

1. **HTTP:** si la solicitud incluye `Origin`, se compara con `ORIGINS_PERMITIDOS`. La autenticación JWT es obligatoria en `/mcp`.
2. **Claims:** se acepta HS256, se exige expiración y se valida la coherencia entre el rol y sus claims. Los claims se adjuntan al contexto después de validar la firma.
3. **MCP:** se selecciona una instancia de servidor por rol. `explicar_consulta` solo se registra para gerente; las otras herramientas se comparten.
4. **PostgreSQL:** cada rol usa un pool y una cuenta distintos. Los permisos SQL de `roles.sql` limitan los objetos disponibles; no se confía exclusivamente en el middleware ni en el modelo.
5. **Consulta:** `consultar` valida una sentencia de lectura, usa una transacción `READ ONLY`, aplica timeout y trunca el resultado al límite configurado. `explicar_consulta` usa `EXPLAIN` sin ejecutar la consulta.

La autorización de PostgreSQL es la última barrera. No amplíes privilegios para resolver un error de una herramienta sin revisar primero el acceso previsto para ese rol.

## Contrato por rol

| Rol de sesión | Usuario PostgreSQL | Tools MCP |
| --- | --- | --- |
| `cliente` | `robotin_cliente` | `listar_vistas`, `describir_vista`, `consultar` |
| `farmaceutico` | `robotin_farmaceutico` | `listar_vistas`, `describir_vista`, `consultar` |
| `gerente` | `robotin_gerente` | Las tres anteriores y `explicar_consulta` |

Los resources `bd://vistas` y `bd://vistas/{nombre}`, y el prompt `pregunta_a_sql`, usan el mismo contexto de rol. Por ello, el catálogo refleja los objetos que ese usuario PostgreSQL puede leer; no es un catálogo global independiente de permisos.

## Límites de consulta

- Solo una sentencia `SELECT` o `WITH ... SELECT` en `consultar`.
- Transacción `READ ONLY` y permisos PostgreSQL de solo lectura.
- `DB_QUERY_TIMEOUT_MS`: 5 000 ms por defecto.
- `DB_DEFAULT_ROW_LIMIT`: 100 filas por defecto.
- `DB_MAX_ROW_LIMIT`: 500 filas máximo por defecto.
- `explicar_consulta`: exclusivo de gerente y sin `ANALYZE`.

Estos límites acotan las peticiones; no reemplazan la definición de permisos ni la protección de la base de datos.

## Componentes

| Ruta | Responsabilidad |
| --- | --- |
| `cmd/server/` | Configura HTTP, healthcheck y apagado ordenado. |
| `internal/auth/` | Valida JWT, claims y encabezado `Origin`. |
| `internal/config/` | Lee variables de entorno y verifica límites y secretos requeridos. |
| `internal/db/` | Mantiene pools PostgreSQL y ejecuta consultas por rol. |
| `internal/sqlguard/` | Restringe la forma de las sentencias aceptadas por `consultar`. |
| `internal/mcpserver/` | Registra tools, resources, prompt y transporte Streamable HTTP. |
| `bd/farmacia/` | Esquema de práctica, datos ficticios, roles y scripts de verificación. |
| `scripts/generar_token.py` | Genera JWT breves para pruebas locales con el secreto de desarrollo. |

## Despliegue local

`docker-compose.yml` levanta PostgreSQL 16 y el servidor en una red de Compose. La aplicación se conecta al host interno `farmacia-db`; el host local publica PostgreSQL en el puerto `5433` y MCP en el `8004` por defecto. `farmacia_datos` conserva los datos entre reinicios.

Compose deshabilita SSL en la red local de práctica. No publiques los puertos ni reutilices esta configuración sin adaptar autenticación, secretos, TLS, red y almacenamiento a un entorno real. Los datos incluidos en `02_datos_ejemplo.sql` son ficticios.
