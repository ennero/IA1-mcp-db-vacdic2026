#!/usr/bin/env python3
"""Genera y verifica tokens JWT (HS256) para probar el servidor MCP Base de datos.

Solo usa la biblioteca estándar de Python. Lee JWT_SECRET del entorno (mínimo 32 caracteres).

Ejemplos:
    export JWT_SECRET="..."
    python3 scripts/generar_token.py --rol cliente --user-id 12 --cliente-id 15
    python3 scripts/generar_token.py --rol farmaceutico --user-id 3 --sucursal-id 2 --minutos 60
    python3 scripts/generar_token.py --rol gerente --user-id 1 --minutos 60
    python3 scripts/generar_token.py --rol gerente --servicio marketing
    python3 scripts/generar_token.py --verificar <token>
"""
import argparse
import base64
import hashlib
import hmac
import json
import os
import sys
import time

ROLES = ("cliente", "farmaceutico", "gerente")
MINUTOS_POR_DEFECTO = 10
LARGO_MINIMO_SECRETO = 32


class TokenInvalido(Exception):
    """El token no cumple el contrato (firma, expiración o claims)."""


def _b64url(datos: bytes) -> str:
    return base64.urlsafe_b64encode(datos).rstrip(b"=").decode("ascii")


def _b64url_decodificar(texto: str) -> bytes:
    return base64.urlsafe_b64decode(texto + "=" * (-len(texto) % 4))


def _json_compacto(objeto: dict) -> bytes:
    return json.dumps(objeto, separators=(",", ":"), sort_keys=True).encode("utf-8")


def validar_claims(claims: dict) -> None:
    """Valida reglas de consistencia de claims según el rol."""
    rol = claims.get("rol")
    if rol not in ROLES:
        raise TokenInvalido(f"rol inválido: {rol!r}")
    if not isinstance(claims.get("user_id"), str) or not claims["user_id"]:
        raise TokenInvalido("user_id debe ser un texto no vacío")
    if not isinstance(claims.get("exp"), int):
        raise TokenInvalido("exp debe ser un entero (segundos desde 1970)")
    cliente_id = claims.get("cliente_id")
    sucursal_id = claims.get("sucursal_id")
    for nombre, valor in (("cliente_id", cliente_id), ("sucursal_id", sucursal_id)):
        if valor is not None and (not isinstance(valor, int) or isinstance(valor, bool)):
            raise TokenInvalido(f"{nombre} debe ser un entero o null")
    es_servicio = bool(claims.get("servicio"))
    if rol == "cliente":
        if cliente_id is None:
            raise TokenInvalido("el rol cliente exige cliente_id")
        if sucursal_id is not None:
            raise TokenInvalido("el rol cliente no lleva sucursal_id")
    elif rol == "farmaceutico":
        if cliente_id is not None:
            raise TokenInvalido("el rol farmaceutico no lleva cliente_id")
        if sucursal_id is None and not es_servicio:
            raise TokenInvalido("el rol farmaceutico exige sucursal_id (salvo tokens de servicio)")
    else:
        if cliente_id is not None or sucursal_id is not None:
            raise TokenInvalido("el rol gerente no lleva cliente_id ni sucursal_id")


def firmar(claims: dict, secreto: str) -> str:
    validar_claims(claims)
    cabecera = _b64url(_json_compacto({"alg": "HS256", "typ": "JWT"}))
    cuerpo = _b64url(_json_compacto(claims))
    firmado = f"{cabecera}.{cuerpo}".encode("ascii")
    firma = hmac.new(secreto.encode("utf-8"), firmado, hashlib.sha256).digest()
    return f"{cabecera}.{cuerpo}.{_b64url(firma)}"


def verificar(token: str, secreto: str, ahora: int | None = None, holgura: int = 30) -> dict:
    partes = token.split(".")
    if len(partes) != 3:
        raise TokenInvalido("el token debe tener tres partes")
    try:
        cabecera = json.loads(_b64url_decodificar(partes[0]))
        claims = json.loads(_b64url_decodificar(partes[1]))
        firma = _b64url_decodificar(partes[2])
    except (ValueError, json.JSONDecodeError) as error:
        raise TokenInvalido("token mal formado") from error
    if cabecera.get("alg") != "HS256":
        raise TokenInvalido("algoritmo no permitido (solo HS256)")
    esperada = hmac.new(secreto.encode("utf-8"), f"{partes[0]}.{partes[1]}".encode("ascii"), hashlib.sha256).digest()
    if not hmac.compare_digest(firma, esperada):
        raise TokenInvalido("firma inválida")
    ahora = int(time.time()) if ahora is None else ahora
    if not isinstance(claims.get("exp"), int):
        raise TokenInvalido("falta exp")
    if claims["exp"] + holgura < ahora:
        raise TokenInvalido("token expirado")
    validar_claims(claims)
    return claims


def _leer_secreto() -> str:
    secreto = os.environ.get("JWT_SECRET", "")
    if len(secreto) < LARGO_MINIMO_SECRETO:
        sys.exit(f"Defina JWT_SECRET en el entorno con al menos {LARGO_MINIMO_SECRETO} caracteres.")
    return secreto


def main() -> None:
    p = argparse.ArgumentParser(description="Genera o verifica un JWT HS256 de Robotín.")
    p.add_argument("--verificar", metavar="TOKEN", help="verifica un token y muestra sus claims")
    p.add_argument("--rol", choices=ROLES)
    p.add_argument("--user-id", help="identificador del usuario (texto)")
    p.add_argument("--cliente-id", type=int, help="obligatorio para el rol cliente")
    p.add_argument("--sucursal-id", type=int, help="obligatorio para farmaceutico (salvo tokens de servicio)")
    p.add_argument("--servicio", help="nombre del servidor que firma un token de servicio (medicina, marketing)")
    vigencia = p.add_mutually_exclusive_group()
    vigencia.add_argument("--minutos", type=int, default=MINUTOS_POR_DEFECTO, help="vigencia desde ahora")
    vigencia.add_argument("--exp", type=int, help="expiración absoluta (segundos desde 1970)")
    args = p.parse_args()
    secreto = _leer_secreto()

    if args.verificar:
        try:
            print(json.dumps(verificar(args.verificar, secreto), indent=2, ensure_ascii=False, sort_keys=True))
        except TokenInvalido as error:
            sys.exit(f"Token inválido: {error}")
        return

    if not args.rol:
        p.error("indique --rol o --verificar")
    exp = args.exp if args.exp is not None else int(time.time()) + args.minutos * 60
    claims = {
        "rol": args.rol,
        "user_id": args.user_id or (f"svc:{args.servicio}" if args.servicio else args.rol),
        "cliente_id": args.cliente_id,
        "sucursal_id": args.sucursal_id,
        "exp": exp,
    }
    if args.servicio:
        claims["servicio"] = args.servicio
    try:
        print(firmar(claims, secreto))
    except TokenInvalido as error:
        sys.exit(f"Claims inválidos: {error}")


if __name__ == "__main__":
    main()
