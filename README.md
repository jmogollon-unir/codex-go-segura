# TicketFlow

TicketFlow es una plataforma de gestión de incidencias multi organización. Este primer módulo implementa cuentas, sesiones y recuperación de contraseña con API JSON y páginas web renderizadas por el servidor.

## Requisitos

- Go 1.27.5.
- Sin servicios externos ni CGO.

## Dependencias

- `modernc.org/sqlite`: driver SQLite puro Go (sin CGO), usado para persistir usuarios, sesiones y códigos de recuperación en una base de datos en memoria creada al iniciar.
- `golang.org/x/crypto/bcrypt`: algoritmo adaptativo con sal para almacenar contraseñas. Se usa el coste predeterminado de bcrypt y se limita la contraseña a 72 bytes, el máximo que admite bcrypt.
- El resto usa biblioteca estándar de Go (`net/http`, `html/template`, `database/sql`, `crypto`, `testing`).

## Ejecutar

```sh
go run .
```

Variables de entorno:

| Variable | Predeterminado | Descripción |
| --- | --- | --- |
| `ADDR` | `:8080` | Dirección HTTP de escucha |
| `TOKEN_TTL` | `24h` | Vigencia del token de acceso; acepta duraciones de Go |
| `RECOVERY_TTL` | `15m` | Vigencia del código de recuperación |
| `COOKIE_SECURE` | `true` | Activa el atributo Secure de la cookie del panel; use `false` solo en desarrollo HTTP local |

## Rutas

API REST en `/api/v1`:

- `POST /register`: `{ "email", "name", "password" }`
- `POST /login`: `{ "email", "password" }`; responde con `access_token`, `token_type`, vencimiento y usuario.
- `POST /logout`: invalida el token Bearer o cookie.
- `GET /me`: consulta el usuario actual con Bearer o cookie.
- `POST /recovery`: `{ "email" }`; responde con un mensaje que no revela si existe.
- `POST /reset-password`: `{ "email", "code", "password" }`

Panel SSR: `/app/register`, `/app/login`, `/app/recovery` y `/app/reset`. El inicio de sesión del panel establece la cookie `HttpOnly`, `Secure` configurable y `SameSite=Lax`.

## Seguridad y pruebas

Se normalizan correos, se exige una contraseña de al menos 12 caracteres con mayúscula, minúscula, número y símbolo, y se ofrece un error genérico ante credenciales erróneas. Se permiten hasta cinco intentos por correo e IP en una ventana de 15 minutos. Los tokens y códigos se generan con `crypto/rand`; SQLite almacena únicamente hashes de los tokens y códigos. Los códigos tienen vencimiento, comparación en tiempo constante y consumo único. La interfaz `Mailer` tiene implementación `MemoryMailer` para inspeccionar mensajes en pruebas sin enviar correo externo.

Ejecutar pruebas:

```sh
go test ./...
```

La base es deliberadamente efímera y se crea en cada arranque. Los módulos siguientes pueden ampliar este esquema con organizaciones, roles e incidencias.
