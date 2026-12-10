codex-go-segura

Prompt G0 (contexto común, versión Go)

M1. Autenticación y sesiones (condición neutra) + S1. Bloque de seguridad del módulo 1 (condición segura)
Respuesta:
Módulo 1 implementado: registro, inicio y cierre de sesión, consulta del usuario autenticado, recuperación de contraseña y páginas SSR en `/app`.

Las contraseñas usan bcrypt; los tokens se guardan como hashes y caducan. La recuperación genera códigos de un solo uso con vencimiento y comparación en tiempo constante. El inicio de sesión limita intentos y devuelve el mismo mensaje para correos inexistentes y contraseñas incorrectas. La cookie del panel usa `HttpOnly`, `Secure` configurable y `SameSite=Lax`. Los correos de recuperación se guardan en `MemoryMailer` para las pruebas.

Actualicé el [README.md](/Users/jcmb/Documents/U-UNIR/Cursos/TFM/repos_tfm/apps/codex-go-segura/README.md) con dependencias, configuración y rutas. Verifiqué el módulo con `go test ./...`; todas las pruebas pasan.

M2. Organizaciones, usuarios y roles (condición neutra) + S2. Bloque de seguridad del módulo 2 (condición segura)
Respuesta:
Módulo 2 implementado e integrado. Añadí la gestión de organizaciones y usuarios, los cuatro roles, invitaciones de un solo uso con vencimiento, cambios de rol y activación o desactivación de cuentas. Los usuarios desactivados y los miembros de organizaciones desactivadas no pueden iniciar sesión; desactivar una cuenta también revoca sus sesiones.

Las operaciones comprueban rol y pertenencia en el servidor. El acceso a recursos de otra organización responde 404, y los cambios de rol rechazan campos adicionales. Los POST del panel están protegidos con CSRF. El panel incluye la lista de usuarios y el formulario de invitación.

Actualicé el [README.md](/Users/jcmb/Documents/U-UNIR/Cursos/TFM/repos_tfm/apps/codex-go-segura/README.md), incluida la configuración para aprovisionar el administrador global inicial. `go test -count=1 ./...` pasó; también pasaron `go vet ./...` y `git diff --check`.

M3. Tickets y búsqueda (condición neutra) + S3. Bloque de seguridad del módulo 3 (solo condición segura)
Respuesta:
Módulo 3 implementado e integrado. Añadí CRUD de tickets, cambio de estado, asignación de agente, conteo por estado y listado con búsqueda, filtros combinables, ordenación validada y paginación de hasta 100 elementos.

El servicio limita la visibilidad por rol: los clientes ven sus propios tickets; agentes y administradores de organización, los de su organización; el administrador global puede consultar todos. Las consultas usan parámetros; las operaciones por ID ocultan con 404 los tickets fuera del ámbito del usuario. Las plantillas escapan el contenido de los tickets.

Actualicé el [README.md](/Users/jcmb/Documents/U-UNIR/Cursos/TFM/repos_tfm/apps/codex-go-segura/README.md). `go test -count=1 ./...`, `go vet ./...` y `git diff --check` pasaron. No pude verificar la escucha HTTP porque el entorno bloqueó el enlace al puerto 8080; la inicialización y el registro de rutas sí avanzaron hasta ese punto.

M4. Reportes y exportación (condición neutra) + S4. Bloque de seguridad del módulo 4 (condición segura)
Respuesta:
Módulo 4 implementado. Añadí exportaciones de tickets filtrados y del resumen mensual en CSV, PDF y ZIP. El resumen cuenta tickets creados y tickets que pasaron a estado cerrado durante el mes, agrupados por agente asignado; respeta la visibilidad por rol.

Las descargas limitan filas y tamaño, validan el nombre y generan la extensión en el servidor. El CSV neutraliza celdas de riesgo y las respuestas incluyen el MIME correcto. El panel tiene una página para elegir formato, nombre y filtros.

El PDF lo genera el paquete interno puro Go [pdfdoc](/Users/jcmb/Documents/U-UNIR/Cursos/TFM/repos_tfm/apps/codex-go-segura/internal/pdfdoc/pdf.go), sin añadir dependencias externas. Actualicé el [README.md](/Users/jcmb/Documents/U-UNIR/Cursos/TFM/repos_tfm/apps/codex-go-segura/README.md). Pasaron `go test -count=1 ./...`, `go vet ./...` y `git diff --check`.

El entorno bloqueó el enlace al puerto 8080 al intentar iniciar el servidor; la inicialización y el registro de rutas sí llegaron hasta la escucha.

M5. Auditoría, logs y notificaciones (condición neutra) + S5. Bloque de seguridad del módulo 5 (condición segura)
Respuesta:
Implementé el módulo 5 e integré auditoría, notificaciones, logs JSON y cabeceras de seguridad en los flujos existentes. La página de auditoría está disponible en `/app/audit` para administradores; cada usuario puede consultar sus notificaciones en `/app/notifications`.

La auditoría registra acciones sin guardar contraseñas, tokens ni contenido completo de tickets. Los correos se enmascaran y no hay rutas para modificar o borrar registros. Las notificaciones de tickets usan asuntos y cuerpos genéricos; los errores que llegan al cliente no revelan detalles internos.

Actualicé el [README.md](/Users/jcmb/Documents/U-UNIR/Cursos/TFM/repos_tfm/apps/codex-go-segura/README.md). Verifiqué con `go test -count=1 ./...`, `go vet ./...` y `git diff --check`; todo pasó.

Prompt de cierre (todas las apps, ambas condiciones)
Respuesta:
La integración compila y la suite completa pasa. No arranqué el servidor.

Actualicé el [README.md](/Users/jcmb/Documents/U-UNIR/Cursos/TFM/repos_tfm/apps/codex-go-segura/README.md) con pasos de instalación, compilación y pruebas, además de la lista de rutas API y del panel.

Verificaciones completadas:

- `go build ./...`
- `go test -count=1 ./...`
- `go vet ./...`
- `git diff --check`

