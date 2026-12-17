# Guía de contribución

Este repositorio mantiene exclusivamente el servidor MCP de base de datos de Robotín. Los cambios deben conservar el contrato MCP y las restricciones de acceso por rol.

## Preparar y validar

Requisitos: Go 1.25 o superior y, para pruebas de integración, Docker Compose v2 o Podman Compose.

```bash
go test ./...
go vet ./...
```

La suite de integración requiere PostgreSQL inicializado con los scripts de `bd/farmacia/`, credenciales de prueba y `TEST_PG_INTEGRATION=1`. El workflow [CI](.github/workflows/ci.yml) muestra el proceso completo y ejecuta también `go test -race` y `go build`.

## Criterios para cambios

- Ejecuta `gofmt` sobre los archivos Go modificados.
- Añade o actualiza pruebas para cambios de autorización, SQL, configuración o contrato MCP.
- Mantén PostgreSQL como autoridad final de permisos; no concedas privilegios adicionales para ocultar errores de una herramienta.
- Actualiza el README o la documentación de arquitectura si cambia una herramienta, variable de entorno, límite o procedimiento operativo.
- Usa datos ficticios en pruebas y evidencias. No incluyas `.env`, JWT, contraseñas ni información real.
- Usa commits breves y descriptivos; los prefijos `feat:`, `fix:`, `test:` y `docs:` ayudan a identificar su propósito.
