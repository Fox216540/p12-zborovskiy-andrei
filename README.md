# Mi Blog

Blog personal hecho con Go y PostgreSQL. En producción, Docker Compose ejecuta Caddy para HTTPS y archivos estáticos, Go/Gin para las páginas y la API, y GORM para acceder a PostgreSQL.

**Producción:** [https://mi-blog.duckdns.org](https://mi-blog.duckdns.org)

**Código fuente:** [GitHub](https://github.com/Fox216540/p12-zborovskiy-andrei)

## Funcionalidades

- Página principal con artículos ordenados por fecha y un resumen de cada uno.
- Artículos guardados como archivos HTML en `entradas/`; se conservan las direcciones de los artículos existentes.
- Administración con editor TipTap, borradores, guardado automático, vista previa, formato, imágenes y publicación explícita.
- Las ediciones de un artículo publicado se preparan en una copia privada. La versión pública no cambia hasta publicar los cambios.
- Comentarios de visitantes guardados en PostgreSQL y moderación desde la administración.
- Canales RSS 2.0 y Atom 1.0 generados a partir de los artículos publicados.
- Inicio de sesión con contraseña y Bearer JWT: token de acceso de corta duración y token de actualización rotativo.
- Contrato OpenAPI en `api/openapi.yaml`, fuente de los modelos y las rutas Gin generados.

## Capturas de pantalla

Las capturas se hicieron en la versión local de desarrollo. La portada muestra entradas de la base de desarrollo. El editor muestra un borrador de ejemplo que se eliminó después de la captura y nunca se publicó.

### Página principal

![Página principal del blog](docs/screenshots/sitio.png)

*Ejemplo de la página principal.*

### Administración: editor de artículos

![Administración con el editor de artículos abierto](docs/screenshots/admin-editor.png)

*Ejemplo del editor de artículos en la administración.*

## Estructura del proyecto

```text
api/                    Contrato OpenAPI y configuración del generador
backend/                Aplicación Go, configuración, GORM y API
frontend/src/           JavaScript de administración y editor TipTap
frontend/assets/        CSS y paquete JavaScript para el navegador
frontend/templates/     Plantillas HTML
entradas/               Artículos HTML de origen
uploads/                Carpeta de imágenes para ejecución sin Docker
Dockerfile              Imágenes del backend y de Caddy
compose.yaml            Servicios de producción
compose.dev.yaml        Servicios locales sin Caddy
Makefile                Comandos de compilación y desarrollo
```

En producción, Docker guarda PostgreSQL, artículos, borradores, imágenes y datos de certificados en volúmenes persistentes. Los borradores están en `blog_drafts`, los artículos en `blog_posts` y las imágenes en `blog_uploads`.

## Puesta en marcha en producción

Necesitas Docker Engine con Docker Compose, el dominio `mi-blog.duckdns.org` apuntando a la IP del servidor, y los puertos TCP 80 y 443 accesibles desde Internet. UDP 443 es opcional y permite HTTP/3. Si el registro DNS ya apunta a la IP correcta, no hace falta un contenedor ni un token de DuckDNS.

1. Crea `.env` a partir del ejemplo:

   ```sh
   cp .env.example .env
   ```

2. Define valores únicos para `POSTGRES_PASSWORD`, `ADMIN_PASSWORD` y `JWT_SECRET`. `JWT_SECRET` debe tener al menos 32 bytes aleatorios. Genera dos valores distintos:

   ```sh
   openssl rand -hex 32
   openssl rand -hex 32
   ```

   Usa el primero para `POSTGRES_PASSWORD` y el segundo para `JWT_SECRET`. Elige una contraseña larga y exclusiva para el administrador. Para PostgreSQL, utiliza una cadena hexadecimal para que los caracteres especiales no rompan la URL de conexión que Compose entrega al backend. No publiques `.env` ni reutilices valores de ejemplo como secretos reales.

   También puedes guardar un hash bcrypt en `ADMIN_PASSWORD_HASH_B64`. Genéralo con:

   ```sh
   cd backend && go run . hash-password 'una contraseña larga'
   ```

   Copia el resultado en `.env` y deja `ADMIN_PASSWORD` vacío. Se admite el nombre antiguo `SESSION_KEY` para facilitar una migración; en instalaciones nuevas usa `JWT_SECRET`.

3. Compila e inicia los servicios:

   ```sh
   docker compose up -d --build
   ```

   También puedes ejecutar `make up`. Comprueba el estado y consulta los registros con:

   ```sh
   docker compose ps
   docker compose logs -f backend caddy
   ```

Caddy obtiene y renueva automáticamente el certificado TLS del dominio. PostgreSQL solo está disponible dentro de la red de Docker y no publica un puerto en Internet. `make down` detiene los servicios de producción sin borrar los volúmenes. No uses `docker compose down -v` salvo que quieras eliminar también los datos persistentes.

## Desarrollo local

El entorno local inicia PostgreSQL y el backend sin Caddy. Abre [http://localhost:8080](http://localhost:8080). Este entorno usa contenedores y volúmenes con el prefijo `blog-dev`, separados de los de producción.

```sh
make dev
make dev-logs
make dev-down
```

`make dev` y `make dev-down` combinan `compose.yaml` con `compose.dev.yaml`. Las variables se leen del archivo `.env` de la raíz. En desarrollo, el backend sirve los archivos estáticos; en producción los sirve Caddy.

## Administración y artículos

Abre `/admin` e inicia sesión con `ADMIN_PASSWORD` o con la contraseña correspondiente al hash bcrypt configurado.

- **Crear un artículo:** pulsa «Nuevo artículo». Se crea un borrador privado que no aparece en el sitio hasta que lo publiques.
- **Editar:** pulsa «Editar» en un artículo publicado. La administración crea una copia de trabajo y conserva intacta la versión pública.
- **Guardar:** los cambios se guardan automáticamente. También puedes pulsar «Guardar borrador».
- **Vista previa:** «Vista previa» muestra el HTML depurado antes de publicar.
- **Publicar:** «Publicar» añade un artículo nuevo. «Publicar cambios» reemplaza la versión pública con la copia editada.
- **Descartar cambios:** al eliminar la copia de trabajo, el artículo publicado permanece sin cambios.
- **Formato:** el editor permite deshacer y rehacer, aplicar negrita y cursiva, crear encabezados H2/H3, listas, citas, enlaces e imágenes.
- **Imágenes:** admite JPEG, PNG, GIF y WebP de hasta 5 MB. Se guardan separadas de los artículos en `blog_uploads` y se insertan mediante enlaces.

La interfaz pública y los controles de administración están actualmente en español. El HTML se depura antes de guardarlo y mostrarlo. Los artículos publicados tienen direcciones como `/entradas/AAAA-MM-DD-titulo.html`. La portada y los feeds se generan con los artículos publicados; los borradores no se muestran.

## Comentarios y canales RSS/Atom

Los visitantes pueden comentar debajo de un artículo. GORM guarda los comentarios en PostgreSQL; desde la administración se pueden consultar los comentarios recientes y eliminarlos.

Los canales se generan al solicitarlos:

- [RSS 2.0](https://mi-blog.duckdns.org/rss.xml) — `/rss.xml`
- [Atom 1.0](https://mi-blog.duckdns.org/atom.xml) — `/atom.xml`

## Autenticación de la API

La administración envía `Authorization: Bearer <access_token>` en las llamadas a la API. El JWT de acceso dura 15 minutos y solo se conserva en la memoria de JavaScript; no se guarda en `localStorage` ni en `sessionStorage`.

El token de actualización es aleatorio y opaco. Solo viaja en una cookie `HttpOnly`, con `SameSite=Strict`, limitada a `/api/auth` y marcada `Secure` al usar HTTPS. Dura como máximo 30 días y se rota en cada uso. PostgreSQL guarda únicamente su hash SHA-256. Si se reutiliza un token ya sustituido, se revoca toda su familia. Al cerrar sesión se revoca la familia del token de actualización; un token de acceso ya emitido puede seguir vigente hasta 15 minutos.

Rutas principales:

| Ruta | Función |
| --- | --- |
| `POST /api/auth/token` | Iniciar sesión y obtener un token de acceso y una cookie de actualización |
| `POST /api/auth/refresh` | Renovar el token de acceso y rotar la cookie de actualización |
| `POST /api/auth/logout` | Revocar la sesión de actualización |
| `GET /api/admin` | Consultar artículos publicados, borradores y comentarios |
| `POST /api/admin/drafts` | Crear un borrador o una copia de trabajo |
| `GET/PUT/DELETE /api/admin/drafts/{draftID}` | Consultar, guardar o eliminar un borrador |
| `POST /api/admin/drafts/{draftID}/publish` | Publicar el borrador o sus cambios |
| `POST /api/admin/preview` | Obtener una vista previa del contenido depurado |
| `POST /api/admin/uploads` | Subir una imagen |
| `DELETE /api/admin/comments/{id}` | Eliminar un comentario |

Todas las rutas `/api/admin/*` requieren un token de acceso Bearer. El servidor limita los intentos de inicio de sesión y comprueba `Origin` al renovar o cerrar una sesión. Redis no es necesario: PostgreSQL guarda el estado de los tokens de actualización.

## OpenAPI, compilación y comandos

`api/openapi.yaml` es la fuente de las rutas y los modelos de la API. Después de modificarlo, regenera el código Go con:

```sh
make generate
```

`oapi-codegen` está fijado como dependencia de herramientas de Go. El código generado está en `backend/api/generated.go`; el Dockerfile también ejecuta la generación al compilar la aplicación.

El código de administración está en `frontend/src/admin.js` y su paquete para el navegador en `frontend/assets/admin.js`. Node.js solo se necesita para cambiar o volver a compilar el frontend, no para ejecutar los contenedores de producción:

```sh
make frontend-build
```

Comandos disponibles en el Makefile:

| Comando | Acción |
| --- | --- |
| `make up` | Compilar e iniciar producción |
| `make down` | Detener producción sin borrar los volúmenes |
| `make dev` | Iniciar el entorno local sin Caddy |
| `make dev-logs` | Consultar los registros del backend y PostgreSQL locales |
| `make dev-down` | Detener el entorno local |
| `make build` | Compilar las imágenes de producción sin iniciarlas |
| `make generate` | Regenerar el código Go desde OpenAPI |
| `make frontend-build` | Compilar el frontend |
| `make test` | Ejecutar las pruebas Go del backend |

## Variables de entorno

`godotenv` carga `.env`; las variables definidas en el proceso tienen prioridad. Variables principales de Compose:

| Variable | Función |
| --- | --- |
| `POSTGRES_DB` | Nombre de la base de datos PostgreSQL |
| `POSTGRES_USER` | Usuario de PostgreSQL |
| `POSTGRES_PASSWORD` | Contraseña de PostgreSQL; usa una cadena hexadecimal para la URL de conexión |
| `ADMIN_PASSWORD` | Contraseña del administrador; alternativamente, configura un hash bcrypt |
| `ADMIN_PASSWORD_HASH_B64` | Hash bcrypt de la contraseña del administrador codificado en base64 |
| `JWT_SECRET` | Secreto para firmar JWT, con un mínimo de 32 bytes |

Otras variables del backend: `ADDR`, `GIN_MODE`, `DATABASE_URL`, `SITE_URL`, `POSTS_DIR`, `DRAFTS_DIR`, `UPLOADS_DIR`, `ASSETS_DIR`, `TEMPLATE_FILE` y `ENV_FILE`. Compose configura las rutas y `DATABASE_URL`; normalmente no hace falta modificarlas. Para iniciar el backend fuera de Compose, puedes establecer `DATABASE_URL` manualmente. PostgreSQL es necesario para los comentarios y las sesiones renovables de administración.

## Persistencia y copias de seguridad

Compose utiliza los volúmenes `postgres_data`, `blog_posts`, `blog_drafts`, `blog_uploads`, `caddy_data` y `caddy_config`. El entorno local tiene volúmenes independientes con el prefijo `blog-dev_`. El comando habitual `docker compose down` no los elimina.

Al crear por primera vez el volumen `blog_posts`, Docker lo inicializa con los artículos `entradas/` incluidos en la imagen. Si el volumen ya existe, Docker no copia automáticamente los archivos nuevos de la imagen. Antes de migrar o eliminar volúmenes, crea copias de seguridad de PostgreSQL, artículos, borradores e imágenes.
