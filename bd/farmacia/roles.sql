-- Proyecto 2 · Robotín · Base de la farmacia · roles.sql
-- Configura los roles de PostgreSQL por nivel de acceso, vistas seguras y privilegios mínimos.
-- No contiene contraseñas reales: se leen de variables psql (-v) o del entorno (ROBOTIN_*_PASSWORD).
--
-- Uso manual:
--   psql -U postgres -d farmacia -f roles.sql

\set ON_ERROR_STOP on
SET client_encoding = 'UTF8';

\if :{?robotin_cliente_password}
\else
  \getenv robotin_cliente_password ROBOTIN_CLIENTE_PASSWORD
\endif

\if :{?robotin_farmaceutico_password}
\else
  \getenv robotin_farmaceutico_password ROBOTIN_FARMACEUTICO_PASSWORD
\endif

\if :{?robotin_gerente_password}
\else
  \getenv robotin_gerente_password ROBOTIN_GERENTE_PASSWORD
\endif

\if :{?robotin_auth_password}
\else
  \getenv robotin_auth_password ROBOTIN_AUTH_PASSWORD
\endif

BEGIN;

SET search_path = farmacia, public;

SELECT
  set_config('robotin.cliente_pass', :'robotin_cliente_password', true) AS c_pass,
  set_config('robotin.farmaceutico_pass', :'robotin_farmaceutico_password', true) AS f_pass,
  set_config('robotin.gerente_pass', :'robotin_gerente_password', true) AS g_pass,
  set_config('robotin.auth_pass', :'robotin_auth_password', true) AS a_pass
\gset

\unset c_pass
\unset f_pass
\unset g_pass
\unset a_pass

-- 1. Creación / actualización de roles de solo lectura (nunca superusuario ni dueño de tablas)
DO $$
DECLARE
  v_cliente_pass      text := current_setting('robotin.cliente_pass', true);
  v_farmaceutico_pass text := current_setting('robotin.farmaceutico_pass', true);
  v_gerente_pass      text := current_setting('robotin.gerente_pass', true);
  v_auth_pass         text := current_setting('robotin.auth_pass', true);
  v_rol               record;
BEGIN
  IF v_cliente_pass IS NULL OR btrim(v_cliente_pass) = '' THEN
    RAISE EXCEPTION 'Debe definir ROBOTIN_CLIENTE_PASSWORD antes de ejecutar roles.sql';
  END IF;
  IF v_farmaceutico_pass IS NULL OR btrim(v_farmaceutico_pass) = '' THEN
    RAISE EXCEPTION 'Debe definir ROBOTIN_FARMACEUTICO_PASSWORD antes de ejecutar roles.sql';
  END IF;
  IF v_gerente_pass IS NULL OR btrim(v_gerente_pass) = '' THEN
    RAISE EXCEPTION 'Debe definir ROBOTIN_GERENTE_PASSWORD antes de ejecutar roles.sql';
  END IF;

  FOR v_rol IN
    SELECT * FROM (VALUES
      ('robotin_cliente',      v_cliente_pass),
      ('robotin_farmaceutico', v_farmaceutico_pass),
      ('robotin_gerente',      v_gerente_pass)
    ) AS t(nombre, pass)
  LOOP
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = v_rol.nombre) THEN
      EXECUTE format(
        'CREATE ROLE %I WITH LOGIN PASSWORD %L NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS',
        v_rol.nombre, v_rol.pass
      );
    ELSE
      EXECUTE format(
        'ALTER ROLE %I WITH LOGIN PASSWORD %L NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS',
        v_rol.nombre, v_rol.pass
      );
    END IF;

    EXECUTE format('ALTER ROLE %I SET search_path = farmacia, public', v_rol.nombre);
    EXECUTE format('ALTER ROLE %I SET default_transaction_read_only = on', v_rol.nombre);
    EXECUTE format('ALTER ROLE %I SET statement_timeout = %L', v_rol.nombre, '5000ms');
  END LOOP;

  IF v_auth_pass IS NOT NULL AND btrim(v_auth_pass) <> '' THEN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'robotin_auth') THEN
      EXECUTE format(
        'CREATE ROLE robotin_auth WITH LOGIN PASSWORD %L NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS',
        v_auth_pass
      );
    ELSE
      EXECUTE format(
        'ALTER ROLE robotin_auth WITH LOGIN PASSWORD %L NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS',
        v_auth_pass
      );
    END IF;
    ALTER ROLE robotin_auth SET search_path = farmacia, public;
    ALTER ROLE robotin_auth SET default_transaction_read_only = on;
    ALTER ROLE robotin_auth SET statement_timeout = '5000ms';
  END IF;
END
$$;

-- 2. Vistas por nivel de visibilidad

-- 2.1 Vista pública para clientes (sin costos, existencias numéricas, clientes ni ventas)
CREATE OR REPLACE VIEW farmacia.v_catalogo_publico AS
WITH ultimo_inventario AS (
  SELECT DISTINCT ON (i.producto_id, i.sucursal_id)
    i.producto_id,
    i.sucursal_id,
    i.existencias
  FROM farmacia.inventario AS i
  ORDER BY i.producto_id, i.sucursal_id, i.fecha DESC
),
disponibilidad AS (
  SELECT
    ui.producto_id,
    COALESCE(SUM(ui.existencias), 0) > 0 AS disponible
  FROM ultimo_inventario AS ui
  JOIN farmacia.sucursal AS s ON s.sucursal_id = ui.sucursal_id
  WHERE s.estado = 'abierta'
  GROUP BY ui.producto_id
)
SELECT
  p.producto_id,
  p.nombre,
  p.principio_activo,
  l.nombre AS laboratorio,
  p.presentacion,
  p.categoria,
  p.precio_venta,
  p.requiere_receta,
  COALESCE(d.disponible, false) AS disponible
FROM farmacia.producto AS p
JOIN farmacia.laboratorio AS l ON l.laboratorio_id = p.laboratorio_id
LEFT JOIN disponibilidad AS d ON d.producto_id = p.producto_id;

COMMENT ON VIEW farmacia.v_catalogo_publico IS
  'Catálogo público de productos con precio de venta y disponibilidad booleana (sin costos ni cantidades exactas).';
COMMENT ON COLUMN farmacia.v_catalogo_publico.disponible IS
  'Indica si existen unidades disponibles en al menos una sucursal abierta.';

-- 2.2 Vistas operativas para farmacéutico (y gerente)
CREATE OR REPLACE VIEW farmacia.v_catalogo_medicamentos AS
SELECT
  p.producto_id,
  p.nombre,
  p.principio_activo,
  l.nombre AS laboratorio,
  l.tipo AS tipo_laboratorio,
  p.presentacion,
  p.categoria,
  p.precio_venta,
  p.requiere_receta
FROM farmacia.producto AS p
JOIN farmacia.laboratorio AS l ON l.laboratorio_id = p.laboratorio_id;

COMMENT ON VIEW farmacia.v_catalogo_medicamentos IS
  'Catálogo farmacéutico completo con laboratorio, tipo (marca o genérico), presentación y requerimiento de receta.';

CREATE OR REPLACE VIEW farmacia.v_inventario_sucursal AS
WITH ultimo_inventario AS (
  SELECT DISTINCT ON (i.producto_id, i.sucursal_id)
    i.producto_id,
    i.sucursal_id,
    i.fecha,
    i.existencias
  FROM farmacia.inventario AS i
  ORDER BY i.producto_id, i.sucursal_id, i.fecha DESC
)
SELECT
  p.producto_id,
  p.nombre AS producto,
  p.principio_activo,
  p.presentacion,
  p.categoria,
  p.requiere_receta,
  s.sucursal_id,
  s.nombre AS sucursal,
  s.region,
  s.estado AS estado_sucursal,
  ui.fecha AS fecha_actualizacion,
  ui.existencias
FROM ultimo_inventario AS ui
JOIN farmacia.producto AS p ON p.producto_id = ui.producto_id
JOIN farmacia.sucursal AS s ON s.sucursal_id = ui.sucursal_id;

COMMENT ON VIEW farmacia.v_inventario_sucursal IS
  'Existencias más recientes por producto y sucursal.';

CREATE OR REPLACE VIEW farmacia.v_sucursales AS
SELECT
  s.sucursal_id,
  s.nombre,
  s.region,
  s.fecha_apertura,
  s.estado
FROM farmacia.sucursal AS s;

COMMENT ON VIEW farmacia.v_sucursales IS
  'Sucursales de la cadena de farmacias con región, fecha de apertura y estado.';

CREATE OR REPLACE VIEW farmacia.v_enfermedades AS
SELECT
  e.enfermedad_id,
  e.nombre,
  e.origen,
  e.sintomas,
  e.gravedad
FROM farmacia.enfermedad AS e;

COMMENT ON VIEW farmacia.v_enfermedades IS
  'Enfermedades registradas con origen, síntomas y gravedad.';

CREATE OR REPLACE VIEW farmacia.v_producto_enfermedad AS
SELECT
  p.producto_id,
  p.nombre AS producto,
  p.principio_activo,
  p.presentacion,
  p.requiere_receta,
  e.enfermedad_id,
  e.nombre AS enfermedad,
  e.gravedad
FROM farmacia.producto_enfermedad AS pe
JOIN farmacia.producto AS p ON p.producto_id = pe.producto_id
JOIN farmacia.enfermedad AS e ON e.enfermedad_id = pe.enfermedad_id;

COMMENT ON VIEW farmacia.v_producto_enfermedad IS
  'Relación de productos indicados por cada enfermedad.';

-- 2.3 Vistas gerenciales y analíticas (exclusivas de gerente)
CREATE OR REPLACE VIEW farmacia.v_productos_costos AS
SELECT
  p.producto_id,
  p.nombre,
  p.principio_activo,
  l.nombre AS laboratorio,
  l.tipo AS tipo_laboratorio,
  p.presentacion,
  p.categoria,
  p.precio_venta,
  p.costo,
  (p.precio_venta - p.costo) AS margen_unitario,
  p.requiere_receta
FROM farmacia.producto AS p
JOIN farmacia.laboratorio AS l ON l.laboratorio_id = p.laboratorio_id;

COMMENT ON VIEW farmacia.v_productos_costos IS
  'Catálogo gerencial de productos con costo unitario, precio de venta y margen.';

CREATE OR REPLACE VIEW farmacia.v_clientes AS
SELECT
  c.cliente_id,
  c.nombre,
  c.genero,
  c.fecha_nacimiento,
  c.correo,
  c.municipio,
  c.afiliado_lealtad,
  c.fecha_registro
FROM farmacia.cliente AS c;

COMMENT ON VIEW farmacia.v_clientes IS
  'Registro demográfico y de lealtad de clientes (exclusivo para gerente).';

CREATE OR REPLACE VIEW farmacia.v_ventas AS
SELECT
  v.venta_id,
  v.fecha,
  v.sucursal_id,
  s.nombre AS sucursal,
  s.region,
  v.cliente_id,
  v.total
FROM farmacia.venta AS v
JOIN farmacia.sucursal AS s ON s.sucursal_id = v.sucursal_id;

COMMENT ON VIEW farmacia.v_ventas IS
  'Encabezado de ventas por sucursal y cliente (exclusivo para gerente).';

CREATE OR REPLACE VIEW farmacia.v_detalle_venta AS
SELECT
  dv.detalle_id,
  dv.venta_id,
  v.fecha,
  v.sucursal_id,
  v.cliente_id,
  dv.producto_id,
  p.nombre AS producto,
  p.categoria,
  dv.cantidad,
  dv.precio_unitario,
  dv.descuento,
  ROUND(dv.cantidad * dv.precio_unitario * (1 - dv.descuento / 100.0), 2) AS subtotal
FROM farmacia.detalle_venta AS dv
JOIN farmacia.venta AS v ON v.venta_id = dv.venta_id
JOIN farmacia.producto AS p ON p.producto_id = dv.producto_id;

COMMENT ON VIEW farmacia.v_detalle_venta IS
  'Detalle de líneas de venta con producto, cantidad, precio, descuento y subtotal.';

CREATE OR REPLACE VIEW farmacia.v_abastecimiento AS
SELECT
  a.abastecimiento_id,
  a.laboratorio_id,
  l.nombre AS laboratorio,
  a.producto_id,
  p.nombre AS producto,
  a.sucursal_id,
  s.nombre AS sucursal,
  a.fecha_pedido,
  a.fecha_entrega,
  a.cantidad_pedida,
  a.cantidad_entregada,
  a.estado
FROM farmacia.abastecimiento AS a
JOIN farmacia.laboratorio AS l ON l.laboratorio_id = a.laboratorio_id
JOIN farmacia.producto AS p ON p.producto_id = a.producto_id
JOIN farmacia.sucursal AS s ON s.sucursal_id = a.sucursal_id;

COMMENT ON VIEW farmacia.v_abastecimiento IS
  'Pedidos y entregas de laboratorio por producto y sucursal.';

CREATE OR REPLACE VIEW farmacia.v_promociones AS
SELECT
  pr.promocion_id,
  pr.nombre,
  pr.producto_id,
  p.nombre AS producto,
  pr.categoria,
  pr.sucursal_id,
  s.nombre AS sucursal,
  pr.fecha_inicio,
  pr.fecha_fin,
  pr.descuento_pct
FROM farmacia.promocion AS pr
LEFT JOIN farmacia.producto AS p ON p.producto_id = pr.producto_id
LEFT JOIN farmacia.sucursal AS s ON s.sucursal_id = pr.sucursal_id;

COMMENT ON VIEW farmacia.v_promociones IS
  'Promociones vigentes e históricas por producto, categoría y sucursal.';

CREATE OR REPLACE VIEW farmacia.v_eventos_sucursal AS
SELECT
  e.evento_id,
  e.sucursal_id,
  s.nombre AS sucursal,
  s.region,
  e.tipo,
  e.fecha_inicio,
  e.fecha_fin,
  e.descripcion
FROM farmacia.evento_sucursal AS e
JOIN farmacia.sucursal AS s ON s.sucursal_id = e.sucursal_id;

COMMENT ON VIEW farmacia.v_eventos_sucursal IS
  'Eventos operativos de sucursales (aperturas, cierres temporales, remodelaciones y cambios de horario).';

CREATE OR REPLACE VIEW farmacia.v_reporte_epidemiologico AS
SELECT
  r.reporte_id,
  r.region,
  r.semana_inicio,
  r.casos_ira
FROM farmacia.reporte_epidemiologico AS r;

COMMENT ON VIEW farmacia.v_reporte_epidemiologico IS
  'Casos semanales de infecciones respiratorias agudas por región.';

-- 3. Revocar permisos previos y aplicar mínimo privilegio
REVOKE ALL ON SCHEMA farmacia FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA farmacia FROM PUBLIC;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA farmacia FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA farmacia FROM PUBLIC;

REVOKE ALL ON SCHEMA farmacia FROM robotin_cliente, robotin_farmaceutico, robotin_gerente;
REVOKE ALL ON ALL TABLES IN SCHEMA farmacia FROM robotin_cliente, robotin_farmaceutico, robotin_gerente;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA farmacia FROM robotin_cliente, robotin_farmaceutico, robotin_gerente;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA farmacia FROM robotin_cliente, robotin_farmaceutico, robotin_gerente;

-- Acceso al esquema
GRANT USAGE ON SCHEMA farmacia TO robotin_cliente, robotin_farmaceutico, robotin_gerente;

-- 3.1 robotin_cliente: únicamente v_catalogo_publico
GRANT SELECT ON farmacia.v_catalogo_publico TO robotin_cliente;

-- 3.2 robotin_farmaceutico: catálogo e inventario por sucursal + enfermedades (sin ventas, costos ni clientes)
GRANT SELECT ON
  farmacia.v_catalogo_publico,
  farmacia.v_catalogo_medicamentos,
  farmacia.v_inventario_sucursal,
  farmacia.v_sucursales,
  farmacia.v_enfermedades,
  farmacia.v_producto_enfermedad
TO robotin_farmaceutico;

-- 3.3 robotin_gerente: todas las vistas y tablas de negocio en solo lectura (nunca usuario_app)
GRANT SELECT ON
  farmacia.v_catalogo_publico,
  farmacia.v_catalogo_medicamentos,
  farmacia.v_inventario_sucursal,
  farmacia.v_sucursales,
  farmacia.v_enfermedades,
  farmacia.v_producto_enfermedad,
  farmacia.v_productos_costos,
  farmacia.v_clientes,
  farmacia.v_ventas,
  farmacia.v_detalle_venta,
  farmacia.v_abastecimiento,
  farmacia.v_promociones,
  farmacia.v_eventos_sucursal,
  farmacia.v_reporte_epidemiologico,
  farmacia.laboratorio,
  farmacia.producto,
  farmacia.sucursal,
  farmacia.inventario,
  farmacia.cliente,
  farmacia.venta,
  farmacia.detalle_venta,
  farmacia.evento_sucursal,
  farmacia.abastecimiento,
  farmacia.promocion,
  farmacia.reporte_epidemiologico,
  farmacia.enfermedad,
  farmacia.producto_enfermedad
TO robotin_gerente;

-- 3.4 robotin_auth (si existe): solo lectura sobre usuario_app para autenticación en Robotín
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'robotin_auth') THEN
    REVOKE ALL ON SCHEMA farmacia FROM robotin_auth;
    REVOKE ALL ON ALL TABLES IN SCHEMA farmacia FROM robotin_auth;
    GRANT USAGE ON SCHEMA farmacia TO robotin_auth;
    GRANT SELECT ON farmacia.usuario_app TO robotin_auth;
  END IF;
END
$$;

COMMIT;
