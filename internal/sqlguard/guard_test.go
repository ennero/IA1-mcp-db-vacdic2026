package sqlguard

import "testing"

func TestValidateSelectValidQueries(t *testing.T) {
	valid := []string{
		"SELECT nombre, precio_venta FROM farmacia.v_catalogo_publico",
		"  select * from farmacia.v_catalogo_publico limit 5;  ",
		"/* comentario */ WITH resumen AS (SELECT sucursal_id, sum(total) AS monto FROM farmacia.v_ventas GROUP BY 1) SELECT * FROM resumen",
		"SELECT nombre FROM farmacia.v_catalogo_publico WHERE nombre LIKE '%; DROP TABLE venta;%'",
		`SELECT "nombre" FROM farmacia.v_catalogo_publico -- comentario final`,
	}

	for _, q := range valid {
		cleaned, err := ValidateSelect(q)
		if err != nil {
			t.Errorf("consulta válida rechazada (%q): %v", q, err)
		}
		if cleaned == "" {
			t.Errorf("resultado limpio vacío para %q", q)
		}
	}
}

func TestValidateSelectRejectedQueries(t *testing.T) {
	invalid := []string{
		"",
		"   -- solo comentario",
		"INSERT INTO farmacia.producto (nombre) VALUES ('x')",
		"UPDATE farmacia.producto SET precio_venta = 1",
		"DELETE FROM farmacia.venta",
		"DROP TABLE farmacia.venta",
		"SELECT * FROM farmacia.v_catalogo_publico; DROP TABLE farmacia.venta",
		"SELECT * FROM farmacia.v_catalogo_publico; SELECT 1",
		"WITH ins AS (DELETE FROM farmacia.venta RETURNING *) SELECT * FROM ins",
		"SELECT * INTO nueva_tabla FROM farmacia.v_catalogo_publico",
		"COPY farmacia.venta TO '/tmp/x.csv'",
		"DO $$ BEGIN PERFORM 1; END $$",
		"EXPLAIN ANALYZE SELECT * FROM farmacia.v_catalogo_publico",
		"SELECT pg_sleep(10)",
		"SELECT pg_read_file('/etc/passwd')",
		"SELECT 'cadena sin cerrar",
		"SELECT /* comentario sin cerrar 1",
	}

	for _, q := range invalid {
		if _, err := ValidateSelect(q); err == nil {
			t.Errorf("consulta riesgosa o inválida debió ser rechazada: %q", q)
		}
	}
}

func TestValidateLimit(t *testing.T) {
	if got, err := ValidateLimit(0, 100, 500); err != nil || got != 100 {
		t.Fatalf("esperado 100, obtenido %d (%v)", got, err)
	}
	if got, err := ValidateLimit(250, 100, 500); err != nil || got != 250 {
		t.Fatalf("esperado 250, obtenido %d (%v)", got, err)
	}
	for _, bad := range []int{-1, 501} {
		if _, err := ValidateLimit(bad, 100, 500); err == nil {
			t.Errorf("límite %d debió ser rechazado", bad)
		}
	}
}

func TestValidateViewName(t *testing.T) {
	if got, err := ValidateViewName("v_catalogo_publico"); err != nil || got != "v_catalogo_publico" {
		t.Fatalf("esperado v_catalogo_publico, obtenido %q (%v)", got, err)
	}
	if got, err := ValidateViewName("farmacia.V_VENTAS"); err != nil || got != "v_ventas" {
		t.Fatalf("esperado v_ventas, obtenido %q (%v)", got, err)
	}
	for _, bad := range []string{"", "public.users", "pg_catalog.pg_roles", "v_ventas; DROP", "a.b.c"} {
		if _, err := ValidateViewName(bad); err == nil {
			t.Errorf("nombre %q debió ser rechazado", bad)
		}
	}
}
