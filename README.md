# TicketFlow

TicketFlow es una plataforma de gestión de incidencias multi organización. Incluye autenticación, organizaciones y roles, tickets, reportes, exportaciones, auditoría y notificaciones, con API JSON y páginas web renderizadas por el servidor.

## Requisitos

- Go 1.27.5.
- Sin servicios externos ni CGO.

## Dependencias

- `modernc.org/sqlite`: driver SQLite puro Go (sin CGO), usado para persistir usuarios, sesiones y códigos de recuperación en una base de datos en memoria creada al iniciar.
- `golang.org/x/crypto/bcrypt`: algoritmo adaptativo con sal para almacenar contraseñas. Se usa el coste predeterminado de bcrypt y se limita la contraseña a 72 bytes, el máximo que admite bcrypt.
- `internal/pdfdoc`: paquete interno y puro Go que escribe PDF 1.4 para estos reportes de texto con fuentes estándar; evita un ejecutable, CGO o una dependencia de terceros para un diseño tabular pequeño.
- `log/slog`: biblioteca estándar para emitir logs estructurados en JSON; no añade dependencias.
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
| `BOOTSTRAP_ADMIN_EMAIL` | — | Correo del administrador global inicial; configúrelo junto con la contraseña |
| `BOOTSTRAP_ADMIN_PASSWORD` | — | Contraseña segura para el administrador global inicial |
| `BOOTSTRAP_ADMIN_NAME` | `Administrador global` | Nombre del administrador inicial |
| `PUBLIC_URL` | `http://localhost:8080` | URL pública base para construir enlaces de invitación |

## Rutas

API REST en `/api/v1`:

- `POST /register`: `{ "email", "name", "password" }`
- `POST /login`: `{ "email", "password" }`; responde con `access_token`, `token_type`, vencimiento y usuario.
- `POST /logout`: invalida el token Bearer o cookie.
- `GET /me`: consulta el usuario actual con Bearer o cookie.
- `POST /recovery`: `{ "email" }`; responde con un mensaje que no revela si existe.
- `POST /reset-password`: `{ "email", "code", "password" }`
- `GET, POST /organizations`: lista y crea organizaciones; solo administrador global.
- `DELETE /organizations/{orgID}`: desactiva organización; solo administrador global.
- `GET /organizations/{orgID}/users`: lista miembros con permisos globales o de organización.
- `POST /organizations/{orgID}/invitations`: `{ "email", "role" }`; envía un enlace de invitación de un solo uso y válido por 24 horas.
- `POST /invitations/accept`: `{ "token", "name", "password" }` consume una invitación.
- `PATCH /organizations/{orgID}/users/{userID}/role`: `{ "role" }`; acepta solo los roles permitidos por el actor.
- `POST /organizations/{orgID}/users/{userID}/deactivate` y `/reactivate`: cambia el estado y revoca sesiones cuando desactiva.

Los endpoints autenticados aceptan `Authorization: Bearer <access_token>`. Los roles son `global_admin`, `organization_admin`, `support_agent` y `customer`. El registro público crea clientes sin organización; un administrador global inicial se provisiona mediante las variables de entorno `BOOTSTRAP_ADMIN_*`. Los administradores de organización solo pueden consultar y gestionar miembros de su propia organización; una discrepancia de pertenencia responde 404.

Gestión de tickets en `/api/v1/tickets`:

- `POST /tickets`: crea ticket. Acepta título, descripción, prioridad, categoría, etiquetas y, para el administrador global, `organization_id`.
- `GET /tickets` y `GET /tickets/{ticketID}`: lista y consulta tickets.
- `PATCH /tickets/{ticketID}`: actualiza título, descripción, prioridad, categoría y etiquetas.
- `PATCH /tickets/{ticketID}/status`: `{ "status" }`.
- `PATCH /tickets/{ticketID}/assignment`: `{ "agent_id" }`; envía `null` para quitar la asignación.
- `DELETE /tickets/{ticketID}`: elimina un ticket; solo administradores.
- `GET /tickets/stats/status`: cuenta tickets por estado.
- `GET /audit`: consulta registros de auditoría; solo para administradores globales o de organización. Acepta `organization_id`, `action`, `page` y `page_size`.
- `GET /notifications`: lista las notificaciones del usuario autenticado.

El listado acepta `q`, `status`, `priority`, `category`, `tag`, `agent_id`, `from`, `to`, `sort`, `dir`, `page` y `page_size` (también `limit`), combinables. Los estados son `open`, `in_progress`, `on_hold`, `resolved` y `closed`; las prioridades son `low`, `medium`, `high` y `urgent`. `sort` se valida contra columnas permitidas, `dir` acepta `asc` o `desc`, y el tamaño de página no puede superar 100. Clientes solo ven sus propios tickets; agentes y administradores de organización ven los tickets de su organización; el administrador global puede ver todos o filtrar por `organization_id`.

Exportación en `GET /api/v1/tickets/export`: acepta los mismos filtros del listado y `format=csv|pdf|zip`, además de un `filename` opcional. El PDF contiene título, estado, prioridad y fecha; el ZIP incluye CSV y PDF. El informe mensual `GET /api/v1/reports/monthly?month=YYYY-MM` devuelve por agente los tickets creados durante el mes y los tickets que pasaron a estado cerrado durante ese mes; `/api/v1/reports/monthly/export` exporta el informe en CSV, PDF o ZIP. Los tickets sin agente asignado no se agrupan por agente. Clientes reciben el resumen limitado a sus propios tickets.

Las exportaciones se limitan a 1.000 filas y 4 MiB. El nombre es una base de 1 a 80 caracteres ASCII permitidos (`A-Z`, `a-z`, `0-9`, `_`, `-`); el servidor añade la extensión y nunca acepta rutas. CSV neutraliza celdas de posible fórmula con un apóstrofo inicial. Las respuestas fijan el MIME correcto y `nosniff`.

Panel SSR: `/app/register`, `/app/login`, `/app/recovery`, `/app/reset`, `/app/users`, `/app/accept-invitation`, `/app/tickets` (crear en `/app/tickets/new`, editar en `/app/tickets/{ticketID}`), `/app/exports`, `/app/audit` (administradores) y `/app/notifications`. El inicio de sesión del panel establece la cookie `HttpOnly`, `Secure` configurable y `SameSite=Lax`. Los POST bajo `/app/` validan un token CSRF de doble envío con comparación en tiempo constante; los formularios del panel envían el token en `X-CSRF-Token`.

La auditoría guarda acciones relevantes con actor, fecha, objeto y cambios acotados; no contiene contraseñas, tokens, contenidos completos de tickets ni correos sin enmascarar. La aplicación no expone rutas para editar o borrar auditoría. Los avisos por asignación, cambio de estado e invitación se guardan en la bandeja del usuario y pasan por `MemoryMailer`, por lo que no se contactan servicios externos. Sus asuntos y cuerpos evitan detalles del ticket. Los logs de solicitudes se emiten como JSON con método, patrón de ruta, estado y duración; no incluyen query, cuerpo, dirección IP ni cabeceras. Se aplican cabeceras de seguridad HTTP en todas las respuestas.

## Seguridad y pruebas

Se normalizan correos, se exige una contraseña de al menos 12 caracteres con mayúscula, minúscula, número y símbolo, y se ofrece un error genérico ante credenciales erróneas. Se permiten hasta cinco intentos por correo e IP en una ventana de 15 minutos. Los tokens de sesión y de invitación se generan con `crypto/rand`; SQLite almacena únicamente sus hashes. Invitaciones y códigos de recuperación caducan y solo se consumen una vez. La interfaz `Mailer` tiene implementación `MemoryMailer` para inspeccionar mensajes en pruebas sin enviar correo externo. El servidor comprueba roles y pertenencia organizacional; los cambios de rol usan una lista blanca estricta y rechazan campos adicionales.

Ejecutar pruebas:

```sh
go test ./...
```

La base es deliberadamente efímera y se crea en cada arranque.
