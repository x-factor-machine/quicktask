# quicktask

[![CI](https://github.com/x-factor-machine/quicktask/actions/workflows/ci.yml/badge.svg)](https://github.com/x-factor-machine/quicktask/actions/workflows/ci.yml)

API REST en Go para gestión de usuarios, construida con una arquitectura limpia
(handlers → casos de uso → repositorios) y pensada para desplegarse en Kubernetes
mediante un circuito GitOps con Argo CD.

Este repositorio es la **aplicación**. El despliegue (Helm chart, values de GitOps,
Argo CD y el tooling de KIND) vive en repos separados —ver
[El circuito GitOps](#el-circuito-gitops).

## Parte del circuito QuickTask GitOps

| Repo | Rol |
|---|---|
| **`quicktask`** (este repo) | Aplicación: API Go + MongoDB, valida JWT, `/health` y `/ready`. |
| [`quicktask-auth`](https://github.com/x-factor-machine/quicktask-auth) | Emisor de JWT (Quarkus, client credentials, RS256). |
| [`helm-chart-generic-app`](https://github.com/x-factor-machine/helm-chart-generic-app) | Helm chart genérico y reutilizable (**cómo** se despliega). |
| [`gitops-app-values`](https://github.com/x-factor-machine/gitops-app-values) | Values por aplicación (**qué** se despliega). |
| [`gitops-argocd-apps`](https://github.com/x-factor-machine/gitops-argocd-apps) | App of Apps + ApplicationSet de Argo CD (**quién** reconcilia). |
| [`kind-gitops-utility-belt`](https://github.com/x-factor-machine/kind-gitops-utility-belt) | Bootstrap del cluster KIND, tutorial y sitio del proyecto. |

📖 [Tutorial paso a paso](https://x-factor-machine.github.io/kind-gitops-utility-belt/tutorial) · 🌐 [Sitio del proyecto](https://x-factor-machine.github.io/kind-gitops-utility-belt/)

## Stack

- **Go 1.25**
- [chi](https://github.com/go-chi/chi) como router HTTP
- **MongoDB** como almacenamiento (driver oficial)
- **JWT RS256** (`golang-jwt/v5`): valida tokens emitidos por [`quicktask-auth`](https://github.com/x-factor-machine/quicktask-auth)
- **bcrypt** para el hashing de contraseñas
- Imagen final [distroless](https://github.com/GoogleContainerTools/distroless)

## Arquitectura

```
cmd/server            punto de entrada: carga config, conecta Mongo, monta el router
config                carga de configuración desde variables de entorno
internal/
  handlers            adaptadores HTTP (register user, health, readiness)
  middleware          autenticación JWT
  models              entidades (User) y DTOs (UserDTO)
  repositories        interfaz UserRepository + implementación MongoDB
  usecases            lógica de dominio (RegisterUser) y encriptación (bcrypt)
  database            conexión a MongoDB
```

La lógica de dominio (`usecases`) depende de **interfaces** (`UserRepository`,
`PasswordEncrypter`), no de implementaciones concretas, lo que permite testearla con
dobles de prueba y cambiar el almacenamiento sin tocar el dominio.

## Endpoints

| Método | Ruta         | Auth | Descripción                                  |
|--------|--------------|------|----------------------------------------------|
| GET    | `/health`    | No   | Liveness. Responde `200 {"status":"ok"}`.    |
| GET    | `/ready`     | No   | Readiness. Hace ping a MongoDB; `503` si falla. |
| POST   | `/v1/users`  | JWT  | Registra un usuario. Requiere `Authorization: Bearer <jwt>`. |

`/health` y `/ready` existen para los probes de Kubernetes: liveness nunca depende de
dependencias externas; readiness sí verifica MongoDB.

## Configuración (variables de entorno)

| Variable        | Requerida | Default | Descripción                      |
|-----------------|-----------|---------|----------------------------------|
| `MONGO_URI`     | Sí        | —       | URI de conexión a MongoDB.       |
| `MONGO_DB_NAME` | Sí        | —       | Nombre de la base de datos.      |
| `JWT_PUBLIC_KEY_PATH` | Sí  | —       | Ruta a la clave **pública** RSA (PEM, formato PKIX) con la que se valida la firma. |
| `JWT_ISSUER`    | Sí        | —       | `iss` esperado en el token.      |
| `JWT_AUDIENCE`  | Sí        | —       | `aud` esperado en el token.      |
| `PORT`          | No        | `8080`  | Puerto HTTP del servidor.        |

Las variables requeridas se validan al arrancar: si falta alguna, el proceso termina.

### Autenticación

`quicktask` **no emite** tokens: los emite
[`quicktask-auth`](https://github.com/x-factor-machine/quicktask-auth) (Quarkus) con su clave
privada, y aquí solo se valida con la **clave pública**. El middleware exige:

- firma RS256 válida (el algoritmo está fijado: `HS256`, `RS512` o `none` se rechazan),
- `exp` presente y vigente (con 5 s de tolerancia de reloj),
- `iss` y `aud` iguales a `JWT_ISSUER` y `JWT_AUDIENCE`,
- un claim `user_id` de tipo string no vacío.

Cualquier fallo responde `401`. Los casos están cubiertos en
`internal/middleware/jwt_auth_test.go`.

## Correr en local

### Con Go y un MongoDB local

```bash
export MONGO_URI="mongodb://localhost:27017"
export MONGO_DB_NAME="quicktask"
export JWT_PUBLIC_KEY_PATH="/ruta/a/public.pem"   # clave pública de quicktask-auth
export JWT_ISSUER="http://quicktask-auth"
export JWT_AUDIENCE="quicktask"
go run ./cmd/server
```

### Con Docker

```bash
docker build -t quicktask:dev .
docker run --rm -p 8080:8080 \
  -e MONGO_URI="mongodb://host.docker.internal:27017" \
  -e MONGO_DB_NAME="quicktask" \
  -e JWT_PUBLIC_KEY_PATH="/keys/public.pem" \
  -e JWT_ISSUER="http://quicktask-auth" \
  -e JWT_AUDIENCE="quicktask" \
  -v /ruta/a/public.pem:/keys/public.pem:ro \
  quicktask:dev
```

## Tests

### Unitarios (sin dependencias externas)

```bash
go test ./...
```

Cubren la lógica de dominio (`RegisterUser` con dobles de prueba), el encriptador
bcrypt, la carga de configuración, los handlers de health/readiness y el
middleware JWT (token válido, expirado, firma ajena, `iss`/`aud` incorrectos,
claims ausentes y ataques `alg=none` / HS256 / RS512).

### Integración con Docker

Un test de integración levanta un **MongoDB real en un contenedor** con
[testcontainers-go](https://golang.testcontainers.org/) y ejercita el repositorio
contra esa instancia. Requiere un demonio Docker en ejecución y está aislado tras el
build tag `integration`:

```bash
go test -tags=integration ./internal/repositories/...
```

## Build y verificación

```bash
go build ./...
go vet ./...
go test ./...
```

## Integración continua

El workflow de GitHub Actions ([`.github/workflows/ci.yml`](.github/workflows/ci.yml))
se ejecuta de forma manual (`workflow_dispatch`, desde la pestaña *Actions*):

- **Build & Test**: verifica formato (`gofmt`), `go vet`, compila, corre los tests
  unitarios con `-race` y coverage, y los tests de integración con Docker
  (`-tags=integration`, MongoDB vía testcontainers-go).
- **Docker image build**: construye la imagen del `Dockerfile` (sin publicarla) con
  cache de capas, validando que el empaquetado funciona.

El pipeline representa el primer tramo del circuito; la publicación de la imagen a un
registry y el despliegue vía Argo CD se documentan en `kind-gitops-utility-belt`.

## El circuito GitOps

`quicktask` es el primer componente de un circuito GitOps reproducible en local:

| Repo | Rol |
|------|-----|
| **quicktask** (este) | La aplicación. |
| `helm-chart-generic-app` | Chart Helm genérico reutilizable para desplegar apps. |
| `gitops-app-values` | Values por app que parametrizan el chart genérico. |
| `gitops-argocd-apps` | App of Apps + ApplicationSet de Argo CD. |
| `kind-gitops-utility-belt` | Scripts y tooling para levantar todo en KIND. |

Ver [`context.md`](context.md) para el detalle de arquitectura y decisiones de diseño.
