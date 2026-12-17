# IA1-mcp-db-vacdic2026

Servidor MCP de la **tarjeta Base de datos** del proyecto Robotín (Fase 1). Está implementado en Go con el SDK oficial MCP, `pgx` y PostgreSQL. Expone el catálogo y las consultas permitidas por rol mediante **Streamable HTTP** en `/mcp`.

> Alcance: este repositorio implementa únicamente la tarjeta MCP de base de datos; no incluye el agente Robotín ni las otras tarjetas del proyecto.

## Capacidades MCP

| Rol | Tools |
| --- | --- |
| Cliente | `listar_vistas`, `describir_vista`, `consultar` |
| Farmacéutico | `listar_vistas`, `describir_vista`, `consultar` |
| Gerente | Las anteriores y `explicar_consulta` (usa `EXPLAIN`, nunca `ANALYZE`) |

Los tres roles tienen los siguientes resources y prompt:

- Resource `bd://vistas`: lista las vistas y tablas legibles por el usuario PostgreSQL de la sesión.
- Resource template `bd://vistas/{nombre}`: devuelve columnas, tipos, descripción y ejemplo de consulta de un objeto accesible.
- Prompt `pregunta_a_sql(pregunta)`: guía al cliente MCP para verificar primero vistas y columnas, ejecutar solo lectura y explicar cuando el rol no tiene acceso.

`consultar` devuelve el SQL ejecutado, nombres de columnas y filas como tabla; el límite predeterminado es 100 filas y el máximo se controla con `DB_MAX_ROW_LIMIT` (500 por defecto). El máximo de tiempo se configura con `DB_QUERY_TIMEOUT_MS` (5 segundos por defecto).

## Seguridad por rol

- Cada solicitud a `/mcp` requiere un JWT HS256 vigente en `Authorization: Bearer <token>`; también se valida `Origin` cuando se envía.
- El claim de rol elige un pool PostgreSQL independiente (`robotin_cliente`, `robotin_farmaceutico` o `robotin_gerente`). El servidor no sustituye los permisos de la base con instrucciones del modelo.
- `bd/farmacia/roles.sql` aplica privilegios mínimos: cliente solo lee el catálogo público; farmacéutico accede a vistas operativas; gerente tiene acceso analítico de solo lectura.
- Las consultas se validan como una sola sentencia `SELECT` (o `WITH ... SELECT`) y se ejecutan en transacciones `READ ONLY`, con timeout y límite de filas. PostgreSQL sigue siendo la autoridad final de permisos.
- Los secretos locales van en `.env`, ignorado por Git. `.env.example` contiene solamente valores de ejemplo; nunca se deben subir contraseñas ni tokens reales.

## Requisitos

- Go 1.25 o superior para compilar y ejecutar pruebas localmente.
- Docker Compose o Podman Compose para levantar PostgreSQL y el servidor.
- Node.js con `npx` para ejecutar MCP Inspector.

## Ejecución con Compose

1. Copia `.env.example` a `.env` y reemplaza los valores de ejemplo por secretos locales seguros. Define como mínimo `JWT_SECRET` (32 caracteres o más), `POSTGRES_PASSWORD` y las contraseñas `ROBOTIN_*_PASSWORD` de los roles PostgreSQL.
2. Levanta la base de ejemplo y el servidor:

   ```bash
   docker compose up --build -d
   # o: podman compose up --build -d
   ```

3. Comprueba el estado:

   ```bash
   docker compose ps
   curl http://127.0.0.1:8004/healthz
   ```

   La respuesta saludable es `{"status":"ok"}`. El endpoint MCP queda en `http://127.0.0.1:8004/mcp`.

Compose crea una base `farmacia` de práctica y carga esquema, datos de ejemplo, roles y verificaciones desde `bd/farmacia/`. Para volver a inicializarla desde cero hay que detener Compose y eliminar explícitamente el volumen `farmacia_datos`; esto borra los datos persistidos.

## Pruebas

Pruebas unitarias y de servidor MCP:

```bash
go test ./...
go vet ./...
```

La prueba real de permisos PostgreSQL se activa con `TEST_PG_INTEGRATION=1`. Requiere una base preparada con `bd/farmacia/01_esquema.sql`, `02_datos_ejemplo.sql` y `roles.sql`, además de las variables `FARMACIA_DB_*` y `ROBOTIN_*_PASSWORD`. El workflow `.github/workflows/ci.yml` prepara PostgreSQL y ejecuta `go vet`, pruebas unitarias/de integración con `-race` y compilación en cada cambio.

## Verificación con MCP Inspector

Arranca Inspector en otra terminal:

```bash
npx -y @modelcontextprotocol/inspector --web
```

Abre la URL local que imprime (normalmente `http://127.0.0.1:6274`) y agrega un servidor **Streamable HTTP** con endpoint `http://127.0.0.1:8004/mcp`. En **Settings → Custom Headers**, añade `Authorization` con valor `Bearer <JWT>`; genera un token de prueba con el mismo `JWT_SECRET` del servidor, por ejemplo:

```bash
python3 scripts/generar_token.py --rol gerente --user-id 1 --minutos 60
python3 scripts/generar_token.py --rol cliente --user-id 12 --cliente-id 15 --minutos 60
python3 scripts/generar_token.py --rol farmaceutico --user-id 3 --sucursal-id 1 --minutos 60
```

En Inspector verifica:

1. **Tools:** gerente debe ver 4 tools; cliente y farmacéutico, 3. Ejecuta `listar_vistas` y una consulta válida, por ejemplo `SELECT nombre, precio_venta FROM farmacia.v_catalogo_publico ORDER BY producto_id`.
2. **Solo lectura y permisos:** prueba un `UPDATE` con `consultar` (debe rechazarse) y, con cliente, `SELECT * FROM farmacia.v_ventas LIMIT 1` (PostgreSQL debe denegarlo).
3. **Resources:** lee `bd://vistas` y la plantilla `bd://vistas/v_catalogo_publico`.
4. **Prompts:** obtiene `pregunta_a_sql` con una pregunta de negocio.

Las capturas de las pruebas están en [`evidencia-mcp/`](evidencia-mcp/):

- [01 - Consulta exitosa con gerente](evidencia-mcp/01-gerente-consulta-exitosa.png)
- [02 - Rechazo de UPDATE con gerente](evidencia-mcp/02-gerente-consulta-denegada.png)
- [03 - Resource de vistas con gerente](evidencia-mcp/03-gerente-resource-vistas.png)
- [04 - Prompt `pregunta_a_sql`](evidencia-mcp/04-gerente-prompt-pregunta-a-sql.png)
- [05 - Catálogo público visible para cliente](evidencia-mcp/05-cliente-vistas-permitidas.png)
- [06 - PostgreSQL deniega ventas al cliente](evidencia-mcp/06-cliente-acceso-denegado.png)
- [07 - Inventario consultado por farmacéutico](evidencia-mcp/07-farmaceutico-inventario.png)
- [08 - Resource template `bd://vistas/{nombre}`](evidencia-mcp/08-farmaceutico-resource-template.png)
- [09 - Descripción de vista con farmacéutico](evidencia-mcp/09-farmaceutico-describir-vista.png)
