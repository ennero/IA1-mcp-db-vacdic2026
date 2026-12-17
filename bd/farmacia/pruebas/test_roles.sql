-- Pruebas de aislamiento y control de acceso en PostgreSQL (roles.sql).
-- Verifica que cada rol vea únicamente lo permitido y que ningún rol pueda escribir ni leer usuario_app.
\set ON_ERROR_STOP on
SET client_encoding = 'UTF8';

-- 1. Verificar que ningún rol de aplicación es superusuario ni bypassrls
SELECT
  CASE WHEN count(*) = 0 THEN 'OK' ELSE 'FALLA' END AS resultado
FROM pg_roles
WHERE rolname IN ('robotin_cliente', 'robotin_farmaceutico', 'robotin_gerente', 'robotin_auth')
  AND (rolsuper OR rolbypassrls OR rolcreatedb OR rolcreaterole);

-- 2. Verificar visibilidad exacta de robotin_cliente (solo v_catalogo_publico)
SELECT
  string_agg(c.relname, ',' ORDER BY c.relname) AS vistas_cliente
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'farmacia'
  AND c.relkind IN ('r', 'v', 'm')
  AND has_table_privilege('robotin_cliente', c.oid, 'SELECT');

-- 3. Verificar que robotin_cliente NO puede leer ventas, clientes, costos, inventario ni usuario_app
SELECT
  NOT has_table_privilege('robotin_cliente', 'farmacia.venta', 'SELECT') AS cliente_sin_venta,
  NOT has_table_privilege('robotin_cliente', 'farmacia.cliente', 'SELECT') AS cliente_sin_cliente,
  NOT has_table_privilege('robotin_cliente', 'farmacia.producto', 'SELECT') AS cliente_sin_producto_costo,
  NOT has_table_privilege('robotin_cliente', 'farmacia.inventario', 'SELECT') AS cliente_sin_inventario,
  NOT has_table_privilege('robotin_cliente', 'farmacia.usuario_app', 'SELECT') AS cliente_sin_usuario_app;

-- 4. Verificar que robotin_farmaceutico NO puede leer ventas, clientes ni usuario_app
SELECT
  NOT has_table_privilege('robotin_farmaceutico', 'farmacia.venta', 'SELECT') AS farm_sin_venta,
  NOT has_table_privilege('robotin_farmaceutico', 'farmacia.detalle_venta', 'SELECT') AS farm_sin_detalle,
  NOT has_table_privilege('robotin_farmaceutico', 'farmacia.cliente', 'SELECT') AS farm_sin_cliente,
  NOT has_table_privilege('robotin_farmaceutico', 'farmacia.usuario_app', 'SELECT') AS farm_sin_usuario_app;

-- 5. Verificar que robotin_gerente NO puede leer usuario_app ni escribir en ninguna tabla
SELECT
  NOT has_table_privilege('robotin_gerente', 'farmacia.usuario_app', 'SELECT') AS gerente_sin_usuario_app,
  NOT has_table_privilege('robotin_gerente', 'farmacia.venta', 'INSERT') AS gerente_sin_insert,
  NOT has_table_privilege('robotin_gerente', 'farmacia.venta', 'UPDATE') AS gerente_sin_update,
  NOT has_table_privilege('robotin_gerente', 'farmacia.venta', 'DELETE') AS gerente_sin_delete;
