<div align="center">

# Robotín · MCP de base de datos

**Servidor MCP en Go para consultar PostgreSQL por rol, con acceso de solo lectura.**

[![CI](https://github.com/ennero/IA1-mcp-db-vacdic2026/actions/workflows/ci.yml/badge.svg)](https://github.com/ennero/IA1-mcp-db-vacdic2026/actions/workflows/ci.yml)
![Go 1.25+](https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white)
![PostgreSQL 16](https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&logoColor=white)
![MCP Streamable HTTP](https://img.shields.io/badge/MCP-Streamable%20HTTP-5B5FC7)

[Inicio rápido](#inicio-rápido) · [Capacidades](#interfaz-mcp) · [Seguridad](#controles-de-seguridad) · [Pruebas](#pruebas) · [Evidencias](#evidencia-de-mcp-inspector)

</div>

> **Alcance académico:** este repositorio implementa únicamente la tarjeta de base de datos de Robotín (IA1, VACDIC 2026); no incluye el agente ni las demás tarjetas. Los datos cargados por defecto son ficticios. No usar para decisiones clínicas, operaciones reales ni como servicio de producción.

![Consulta de solo lectura ejecutada desde MCP Inspector con el rol gerente](evidencia-mcp/01-gerente-consulta-exitosa.png)

## Resumen

El servidor expone el esquema `farmacia` mediante **Model Context Protocol (MCP)** sobre **Streamable HTTP**. Cada solicitud a `/mcp` se autentica con JWT y se atiende usando la conexión PostgreSQL correspondiente al rol. La base conserva la autoridad final de permisos: el servidor no depende de instrucciones del modelo para proteger los datos.

## Interfaz MCP

### Herramientas

| Herramienta | Cliente | Farmacéutico | Gerente | Propósito |
| --- | :---: | :---: | :---: | --- |
| `listar_vistas` | ✓ | ✓ | ✓ | Enumera tablas y vistas accesibles al rol. |
| `describir_vista` | ✓ | ✓ | ✓ | Devuelve columnas, tipos, descripciones y un ejemplo de consulta. |
| `consultar` | ✓ | ✓ | ✓ | Ejecuta una sola consulta SQL de lectura con límite de filas. |
| `explicar_consulta` | — | — | ✓ | Devuelve `EXPLAIN`, sin `ANALYZE`, para el rol gerente. |

### Recursos y prompt

| Tipo | Identificador | Disponibilidad |
| --- | --- | --- |
| Resource | `bd://vistas` | Catálogo de objetos visibles para el rol de la sesión. |
| Resource template | `bd://vistas/{nombre}` | Columnas, tipos, descripción y ejemplo de un objeto accesible. |
| Prompt | `pregunta_a_sql(pregunta)` | Guía para verificar el esquema y generar una consulta de solo lectura. |

## Arquitectura

```mermaid
flowchart LR
  client["Robotín o MCP Inspector"] -->|"HTTP /mcp + Bearer JWT"| middleware["Middleware HTTP"]
  middleware --> auth["Validación JWT HS256 y Origin si viene"]
  auth --> role{"Rol autenticado"}
  role --> clientServer["Servidor MCP cliente"]
  role --> pharmacyServer["Servidor MCP farmacéutico"]
  role --> managerServer["Servidor MCP gerente"]
  clientServer --> clientPool[("Pool PostgreSQL · robotin_cliente")]
  pharmacyServer --> pharmacyPool[("Pool PostgreSQL · robotin_farmaceutico")]
  managerServer --> managerPool[("Pool PostgreSQL · robotin_gerente")]
  clientPool --> postgres[("PostgreSQL · esquema farmacia")]
  pharmacyPool --> postgres
  managerPool --> postgres
```

La descripción de módulos, límites de confianza, controles de consulta y estructura del repositorio está en [`docs/arquitectura.md`](docs/arquitectura.md).

## Inicio rápido

### Requisitos

- Docker con Docker Compose v2, o Podman con Podman Compose.
- OpenSSL para generar un secreto local (alternativamente, cualquier generador seguro de valores aleatorios).
- Python 3 si quieres generar JWT de prueba con el script incluido.

### Levantar el entorno

```bash
git clone https://github.com/ennero/IA1-mcp-db-vacdic2026.git
cd IA1-mcp-db-vacdic2026
cp .env.example .env
```

Edita `.env` y reemplaza los valores de ejemplo. Usa contraseñas locales únicas y genera `JWT_SECRET` con al menos 32 caracteres; por ejemplo, `openssl rand -base64 48`. No compartas el resultado ni lo subas a Git.

```bash
docker compose up --build -d
docker compose ps
curl --fail http://127.0.0.1:8004/healthz
```

Una respuesta saludable es `{"status":"ok"}`. El endpoint MCP queda en `http://127.0.0.1:8004/mcp`. Para consultar los registros del servidor, ejecuta `docker compose logs -f mcp-base-datos`.

Compose crea la base `farmacia`, carga el esquema y los datos de práctica, configura los roles y espera a que PostgreSQL esté saludable antes de iniciar MCP. `docker compose down` detiene los contenedores y conserva el volumen local. **`docker compose down -v` elimina también los datos persistidos** y vuelve a inicializar la base en el siguiente arranque.

## Configuración

Los valores sensibles se guardan en `.env`, que está excluido de Git. Compose y el servidor usan estas variables:

| Variable | Valor predeterminado o requisito | Uso |
| --- | --- | --- |
| `POSTGRES_PASSWORD` | Obligatorio | Contraseña local del superusuario de PostgreSQL usado para inicializar la base. |
| `JWT_SECRET` | Obligatorio; mínimo 32 caracteres | Firma y validación de JWT HS256. Debe coincidir al generar tokens de prueba. |
| `ROBOTIN_CLIENTE_PASSWORD` | Obligatorio | Contraseña del rol de base `robotin_cliente`. |
| `ROBOTIN_FARMACEUTICO_PASSWORD` | Obligatorio | Contraseña del rol de base `robotin_farmaceutico`. |
| `ROBOTIN_GERENTE_PASSWORD` | Obligatorio | Contraseña del rol de base `robotin_gerente`. |
| `ROBOTIN_AUTH_PASSWORD` | Opcional | Crea el rol complementario `robotin_auth` al inicializar los privilegios. |
| `MCP_PORT` | `8004` | Puerto HTTP publicado y puerto de escucha del servidor. |
| `ORIGINS_PERMITIDOS` | `http://localhost:6274,http://127.0.0.1:6274` en Compose | Lista separada por comas; se valida cuando la solicitud incluye `Origin`. |
| `FARMACIA_DB_HOST` | `farmacia-db` en Compose; `localhost` al ejecutar Go directamente | Host de PostgreSQL. |
| `FARMACIA_DB_PORT` | `5432` dentro de Compose; `5433` para conexión local desde el host | Puerto de PostgreSQL. |
| `FARMACIA_DB_NAME` | `farmacia` | Nombre de la base de datos. |
| `FARMACIA_DB_SSLMODE` | `disable` para el Compose local | Modo SSL de la conexión PostgreSQL. |
| `DB_QUERY_TIMEOUT_MS` | `5000` | Tiempo máximo de ejecución de una consulta. |
| `DB_DEFAULT_ROW_LIMIT` | `100` | Límite de filas por defecto para `consultar`. |
| `DB_MAX_ROW_LIMIT` | `500` | Límite máximo permitido para `consultar`. Debe ser igual o mayor que el límite por defecto. |

Para ejecutar el servidor directamente en el host, prepara PostgreSQL por separado y define las variables de conexión en el entorno. El Compose de desarrollo configura automáticamente el hostname interno y las credenciales requeridas.

## Controles de seguridad

- Todas las solicitudes MCP requieren `Authorization: Bearer <JWT>` vigente, firmado con HS256 y con claims compatibles con el rol. Si se envía `Origin`, debe estar permitido.
- Cliente, farmacéutico y gerente usan pools y usuarios PostgreSQL separados. `roles.sql` otorga privilegios mínimos y establece transacciones de solo lectura y timeout.
- `consultar` acepta una única sentencia `SELECT` (incluido `WITH ... SELECT`) en una transacción `READ ONLY`, con timeout de consulta y límite de filas. PostgreSQL vuelve a aplicar sus permisos.
- `explicar_consulta` solo se registra para gerente y ejecuta `EXPLAIN`, nunca `EXPLAIN ANALYZE`.
- No guardes contraseñas, JWT ni otros secretos en capturas, issues o commits. Los tokens de prueba deben tener una vigencia breve.

Consulta [`SECURITY.md`](SECURITY.md) para el alcance y el proceso de reporte. El detalle técnico está en [`docs/arquitectura.md`](docs/arquitectura.md).

## Pruebas

Pruebas unitarias y análisis estático:

```bash
go test ./...
go vet ./...
```

La prueba de integración PostgreSQL se activa con `TEST_PG_INTEGRATION=1` y requiere la base preparada, las variables de conexión y las contraseñas de los roles. El workflow [`CI`](.github/workflows/ci.yml) es la referencia reproducible: inicializa PostgreSQL 16, aplica el esquema y los permisos, ejecuta `go vet`, `go test -race` y `go build`.

## Verificación con MCP Inspector

1. Con el entorno Compose levantado, inicia MCP Inspector en otra terminal:

   ```bash
   npx -y @modelcontextprotocol/inspector --web
   ```

2. En Inspector, agrega un servidor **Streamable HTTP** con endpoint `http://127.0.0.1:8004/mcp`.
3. En **Settings → Custom Headers**, añade `Authorization` con valor `Bearer <JWT>`. Para generar un token local, exporta el mismo secreto de `.env` y ejecuta, por ejemplo:

   ```bash
   export JWT_SECRET='<mismo valor de JWT_SECRET en .env>'
   python3 scripts/generar_token.py --rol gerente --user-id 1 --minutos 10
   ```

4. Comprueba las herramientas disponibles por rol, una consulta de lectura, el rechazo de `UPDATE`, los recursos y el prompt. El script acepta `cliente`, `farmaceutico` y `gerente`; revisa `python3 scripts/generar_token.py --help` para los claims requeridos por cada rol.

## Evidencia de MCP Inspector

Las capturas muestran llamadas correctas y límites de acceso por rol:

| Evidencia | Captura |
| --- | --- |
| Consulta de solo lectura con gerente | [01 · Consulta exitosa](evidencia-mcp/01-gerente-consulta-exitosa.png) |
| Rechazo de `UPDATE` | [02 · Sentencia denegada](evidencia-mcp/02-gerente-consulta-denegada.png) |
| Catálogo de vistas | [03 · Resource `bd://vistas`](evidencia-mcp/03-gerente-resource-vistas.png) |
| Prompt de consulta | [04 · `pregunta_a_sql`](evidencia-mcp/04-gerente-prompt-pregunta-a-sql.png) |
| Acceso público del cliente | [05 · Vistas permitidas](evidencia-mcp/05-cliente-vistas-permitidas.png) |
| Aislamiento del cliente | [06 · Acceso denegado](evidencia-mcp/06-cliente-acceso-denegado.png) |
| Inventario del farmacéutico | [07 · Consulta de inventario](evidencia-mcp/07-farmaceutico-inventario.png) |
| Definición dinámica | [08 · Resource template](evidencia-mcp/08-farmaceutico-resource-template.png) |
| Descripción de vista | [09 · `describir_vista`](evidencia-mcp/09-farmaceutico-describir-vista.png) |

## Estructura

```text
cmd/server/          Entrada HTTP y apagado ordenado
internal/auth/       Validación de JWT y Origin
internal/config/     Configuración y validación de entorno
internal/db/         Pools PostgreSQL y consultas por rol
internal/mcpserver/  Tools, resources, prompts y transporte MCP
bd/farmacia/         Esquema, datos ficticios, roles y verificaciones
scripts/             Utilidades para JWT de prueba
evidencia-mcp/       Capturas verificadas en MCP Inspector
docs/                Arquitectura y límites de seguridad
```

## Colaborar

Las pautas para ejecutar las pruebas, mantener las fronteras de acceso y documentar cambios están en [`CONTRIBUTING.md`](CONTRIBUTING.md). No se ha añadido una licencia de distribución: consulta al titular antes de reutilizar el código fuera de los permisos que concede GitHub.
