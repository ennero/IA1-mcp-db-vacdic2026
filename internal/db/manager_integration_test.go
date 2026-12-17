package db

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/auth"
	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/config"
)

func loadIntegrationManager(t *testing.T) *Manager {
	t.Helper()
	if os.Getenv("TEST_PG_INTEGRATION") != "1" {
		t.Skip("omitido: defina TEST_PG_INTEGRATION=1 para ejecutar pruebas contra PostgreSQL real")
	}
	cfg, err := config.LoadFromEnv("")
	if err != nil {
		t.Fatalf("error cargando configuración de integración: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	mgr, err := NewManager(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("error creando Manager: %v", err)
	}
	t.Cleanup(mgr.Close)

	if err := mgr.Ping(ctx); err != nil {
		t.Fatalf("PostgreSQL no disponible: %v", err)
	}
	return mgr
}

func TestPostgresRoleIsolationAndReadOnly(t *testing.T) {
	mgr := loadIntegrationManager(t)
	ctx := context.Background()

	// Cliente: únicamente v_catalogo_publico y denegado en venta/usuario_app
	cliViews, err := mgr.ListViews(ctx, auth.RoleCliente)
	if err != nil {
		t.Fatalf("ListViews cliente: %v", err)
	}
	if len(cliViews) != 1 || cliViews[0].Nombre != "v_catalogo_publico" {
		t.Fatalf("cliente debe ver únicamente v_catalogo_publico, vio: %+v", cliViews)
	}
	if _, err := mgr.Query(ctx, auth.RoleCliente, "SELECT * FROM farmacia.venta LIMIT 1", 10); err == nil {
		t.Fatal("cliente no debe poder leer farmacia.venta")
	}
	if _, err := mgr.Query(ctx, auth.RoleCliente, "SELECT * FROM farmacia.usuario_app LIMIT 1", 10); err == nil {
		t.Fatal("cliente no debe poder leer farmacia.usuario_app")
	}
	catRes, err := mgr.Query(ctx, auth.RoleCliente, "SELECT nombre, precio_venta, disponible FROM farmacia.v_catalogo_publico ORDER BY producto_id", 5)
	if err != nil {
		t.Fatalf("consulta catálogo público falló: %v", err)
	}
	if catRes.NumFilas != 5 || !catRes.Truncado {
		t.Fatalf("esperadas 5 filas con truncado=true, obtenido NumFilas=%d Truncado=%v", catRes.NumFilas, catRes.Truncado)
	}

	// Farmacéutico: ve inventario por sucursal, NO ve ventas ni clientes
	if _, err := mgr.Query(ctx, auth.RoleFarmaceutico, "SELECT * FROM farmacia.venta LIMIT 1", 10); err == nil {
		t.Fatal("farmaceutico no debe poder leer farmacia.venta")
	}
	if _, err := mgr.Query(ctx, auth.RoleFarmaceutico, "SELECT * FROM farmacia.cliente LIMIT 1", 10); err == nil {
		t.Fatal("farmaceutico no debe poder leer farmacia.cliente")
	}
	invRes, err := mgr.Query(ctx, auth.RoleFarmaceutico, "SELECT producto, sucursal, existencias FROM farmacia.v_inventario_sucursal LIMIT 5", 10)
	if err != nil || invRes.NumFilas != 5 {
		t.Fatalf("consulta inventario farmacéutico falló: %v (filas=%d)", err, invRes.NumFilas)
	}

	// Gerente: lee ventas, explica consultas sin ANALYZE, pero nunca lee usuario_app
	if _, err := mgr.Query(ctx, auth.RoleGerente, "SELECT * FROM farmacia.usuario_app LIMIT 1", 10); err == nil {
		t.Fatal("gerente no debe poder leer farmacia.usuario_app")
	}
	salesRes, err := mgr.Query(ctx, auth.RoleGerente, "SELECT count(*) AS total FROM farmacia.v_ventas", 10)
	if err != nil || salesRes.NumFilas != 1 {
		t.Fatalf("consulta ventas gerente falló: %v", err)
	}
	expRes, err := mgr.ExplainQuery(ctx, auth.RoleGerente, "SELECT * FROM farmacia.v_ventas LIMIT 5")
	if err != nil || len(expRes.Plan) == 0 {
		t.Fatalf("ExplainQuery gerente falló: %v", err)
	}
	if strings.Contains(strings.ToUpper(expRes.SQLEjecutado), "ANALYZE") {
		t.Fatalf("EXPLAIN nunca debe incluir ANALYZE: %s", expRes.SQLEjecutado)
	}
}
