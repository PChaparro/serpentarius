# Serpentarius

<div align="center">
  <img src="../assets/logo.png" alt="Serpentarius Logo" width="200px" height="200px" />
</div>

[![Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](https://opensource.org/licenses/Apache-2.0)
[![Go Reference](https://pkg.go.dev/badge/github.com/PChaparro/serpentarius.svg)](https://pkg.go.dev/github.com/PChaparro/serpentarius)
[![Go Report Card](https://goreportcard.com/badge/github.com/PChaparro/serpentarius)](https://goreportcard.com/report/github.com/PChaparro/serpentarius)

Serpentarius (Alias "Pájaro Secretario") es un microservicio REST que genera documentos PDF a partir de plantillas HTML para tus proyectos.

## Traducciones 🌐

[English](../../README.md) | [Español](README.md) |

## ¿Qué soluciona Serpentarius? 🤔

Generar PDFs a partir de HTML es una práctica común por la flexibilidad que ofrece (puedes crear casi cualquier diseño usando HTML y CSS). Sin embargo, integrar esta funcionalidad en cada proyecto presenta varios retos:

- **Instalación de navegadores**: Necesitas Chromium para renderizar el HTML, lo que aumenta considerablemente el tamaño de tus imágenes Docker y el consumo de recursos en tus servidores 💸.

- **Alto consumo de recursos**: La generación de PDFs es intensiva computacionalmente. Con un microservicio dedicado, puedes escalar esta funcionalidad de forma independiente 🚀.

- **Optimización con caché**: Serpentarius implementa caché con Redis para evitar generar repetidamente el mismo documento, una característica que no querrías implementar en cada uno de tus proyectos.

Serpentarius resuelve estos problemas exponiendo una API REST que puedes consultar desde cualquier proyecto o lenguaje de programación.

## ¿Qué **NO** soluciona Serpentarius? ❌

- Serpentarius **no** almacena plantillas HTML. Tu proyecto debe encargarse de esto y enviar el HTML en cada solicitud. Esto hace que Serpentarius sea agnóstico en cuanto a tecnologías y lenguajes de programación, **solo necesitas enviar HTML válido y Serpentarius lo convertirá a PDF**.
- Serpentarius **no** optimiza el HTML que recibe. Tu proyecto debe encargarse de aplicar buenas prácticas como usar imágenes con tamaños adecuados, evitar fuentes pesadas y eliminar estilos innecesarios. Esto ayuda a reducir el tamaño del PDF resultante y garantiza un mejor rendimiento. Serpentarius renderiza exactamente lo que recibe, por lo que **no** realiza modificaciones para evitar resultados inesperados.

## Instalación ⬇️

Este proyecto está diseñado para funcionar como un microservicio REST, no como una librería.

Puedes usar Docker o compilar el proyecto para ejecutarlo. En ambos casos, necesitarás:

- Almacenamiento compatible con API de S3 (para guardar documentos generados) 📂
- Servidor compatible con API de Redis (para implementar caché) ⚡
- Chromium o navegador similar (para renderizar los documentos) 🖥️

### Build 🛠️

Para compilar el proyecto necesitas [Go](https://golang.org/dl/).

Una vez clonado el proyecto, compílalo con:

```bash
go build -o serpentarius.bin cmd/http/main.go
```

Esto generará el binario `serpentarius.bin` en la raíz del proyecto, a partir del punto de entrada `cmd/http/main.go`.

Para ejecutarlo:

```bash
./serpentarius.bin
```

### Docker 🐳

Con el proyecto clonado, construye la imagen Docker:

```bash
docker build -f Containerfile -t serpentarius .
```

Y ejecuta el contenedor:

```bash
docker run -p 3001:3001 -e AWS_S3_ENDPOINT_URL=http://localhost:9000 \
  -e AWS_ACCESS_KEY_ID=value \
  -e AWS_SECRET_ACCESS_KEY=value \
  -e AWS_REGION=us-east-1 \
  -e REDIS_HOST=localhost \
  -e REDIS_PORT=6379 \
  -e REDIS_PASSWORD=dragonfly \
  -e REDIS_DB=0 \
  -e AUTH_SECRET=your_secret_key \
  -e CHROMIUM_BINARY_PATH=/usr/bin/chromium \
  -e MAX_CHROMIUM_BROWSERS=1 \
  -e MAX_CHROMIUM_TABS_PER_BROWSER=4 \
  -e MAX_CHROMIUM_TAB_IDLE_SECONDS=30 \
  -e ENVIRONMENT=production \
  serpentarius
```

### Variables de entorno 🌍

Para cualquier método de instalación, configura estas variables en un archivo `.env` o en el entorno:

| Nombre                          | Descripción                                                            | Valor para desarrollo                                                                          |
| ------------------------------- | ---------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------- |
| `AWS_S3_ENDPOINT_URL`           | URL del endpoint de S3                                                 | `http://localhost:9000`                                                                        |
| `AWS_ACCESS_KEY_ID`             | ID de la clave de acceso de AWS                                        | Debes crear un Bucket y copiar el `Access Key ID` de un usuario que tenga acceso al Bucket     |
| `AWS_SECRET_ACCESS_KEY`         | Clave de acceso secreta de AWS                                         | Debes crear un Bucket y copiar el `Secret Access Key` de un usuario que tenga acceso al Bucket |
| `AWS_REGION`                    | Región de AWS donde se encuentra el Bucket                             | Por defecto se usa el valor `us-east-1`                                                        |
| `REDIS_HOST`                    | Hostname del servidor Redis                                            | `localhost`                                                                                    |
| `REDIS_PORT`                    | Puerto del servidor Redis                                              | `6379`                                                                                         |
| `REDIS_PASSWORD`                | Contraseña del servidor Redis                                          | `dragonfly`                                                                                    |
| `REDIS_DB`                      | Base de datos de Redis a utilizar                                      | `0`                                                                                            |
| `REDIS_IDLE_TIMEOUT_MINUTES`    | Minutos sin actividad de Redis antes de cerrar el cliente y reconectarlo automáticamente cuando vuelva a usarse (`0` lo desactiva) | `0`                                                        |
| `AUTH_SECRET`                   | Clave secreta para la autenticación de usuarios                        | No se establece valor por defecto                                                              |
| `CHROMIUM_BINARY_PATH`          | Ruta al binario de Chromium                                            | `/usr/bin/chromium`                                                                            |
| `CHROMIUM_SANDBOX`              | Habilita el sandbox de namespaces de Chromium (desactívalo solo si el runtime bloquea namespaces de usuario) | `true`                                                          |
| `MAX_CHROMIUM_BROWSERS`         | Número máximo de navegadores Chromium concurrentes (`0` lo deriva de `GOMAXPROCS`) | `0` (auto)                                                                        |
| `MAX_CHROMIUM_TABS_PER_BROWSER` | Número máximo de pestañas por navegador Chromium (`0` lo deriva de `GOMAXPROCS`)   | `0` (auto)                                                                        |
| `MAX_CHROMIUM_TAB_IDLE_SECONDS` | Segundos máximos que una página puede estar inactiva antes de cerrarse | `30`                                                                                           |
| `MAX_CHROMIUM_BROWSER_IDLE_SECONDS` | Segundos que un navegador vacío permanece tibio antes de cerrarse | `300`                                                    |
| `MIN_WARM_CHROMIUM_BROWSERS`    | Navegadores vacíos que se mantienen tibios; `0` cierra todos los navegadores inactivos (configúralo en `0` en plataformas serverless que duermen por inactividad de salida) | `1`                                                            |
| `MAX_PDF_PAGE_RENDERS`          | Renders máximos por página antes de reciclarla                          | `100`                                                                                          |
| `MAX_PDF_PAGE_AGE_SECONDS`      | Edad máxima en segundos de una página antes de reciclarla               | `1800`                                                                                         |
| `MAX_PDF_BROWSER_RENDERS`       | Renders máximos por navegador antes de reciclarlo                       | `500`                                                                                          |
| `MAX_PDF_BROWSER_AGE_SECONDS`   | Edad máxima en segundos de un navegador antes de reciclarlo             | `7200`                                                                                         |
| `MAX_PDF_JSON_BODY_BYTES`       | Tamaño máximo del body JSON por request                                 | `12582912` (12 MiB)                                                                            |
| `MAX_PDF_HTML_BYTES`            | Tamaño máximo de la suma de `bodyHTML` por request                      | `5242880` (5 MiB)                                                                              |
| `MAX_PDF_INFLIGHT_REQUESTS`     | Requests PDF concurrentes máximos (`0` deriva de la capacidad del pool) | `0`                                                                                            |
| `MAX_PDF_POOL_QUEUE_WAITERS`    | Ítems máximos esperando una página (`0` deriva de la capacidad del pool) | `0`                                                                                            |
| `MAX_PDF_ITEM_CONCURRENCY_PER_REQUEST` | Ítems máximos renderizados en paralelo por request (`0` deriva de la capacidad del pool) | `0`                                                       |
| `PDF_ACQUIRE_TIMEOUT_SECONDS`   | Segundos máximos esperando una página antes de devolver `503`           | `10`                                                                                           |
| `PDF_ITEM_TIMEOUT_SECONDS`      | Segundos máximos para renderizar un ítem                                | `90`                                                                                           |
| `PDF_SINGLE_ITEM_MODE`          | Finalización de un solo ítem: `optimize` o `fast`                       | `optimize`                                                                                     |
| `PDF_METRICS_INTERVAL_SECONDS`  | Segundos entre logs `pdf_pool_metrics` (`0` lo desactiva)               | `60`                                                                                           |
| `PDF_TEMP_DIR`                  | Directorio para archivos PDF por request (vacío usa el temp del sistema) | Vacío                                                                                         |
| `ENVIRONMENT`                   | Entorno de ejecución (development/production)                          | `development`                                                                                  |

Los valores mostrados en la columna `Valor para desarrollo` son compatibles con el archivo `container-compose.local.yaml` incluido en el proyecto, que configura Dragonfly (alternativa a Redis) y MinIO (alternativa a S3) para desarrollo local. Si usas tus propios servidores, ajusta estas variables según corresponda.

En plataformas que duermen tras un periodo sin tráfico saliente (por ejemplo Railway), configura `REDIS_IDLE_TIMEOUT_MINUTES` en `1` o `2`: de lo contrario, el keepalive TCP del cliente de Redis mantiene el servicio despierto.

El sandbox de namespaces de Chromium está habilitado por defecto. Algunas plataformas de contenedores gestionadas bloquean las syscalls `clone`/`unshare` necesarias para crear namespaces de usuario, por lo que Chromium aborta al iniciar; en esas plataformas configura `CHROMIUM_SANDBOX=false`. El contenedor pasa a ser el límite de aislamiento, así que mantén el sandbox habilitado siempre que el runtime permita namespaces de usuario.

Para generar el secreto de autenticación, puedes usar el siguiente comando:

```bash
openssl rand -base64 64
```

## Ejecución de tests y cobertura 🧪

Para ejecutar todos los tests y generar un reporte de cobertura, usa:

```bash
make test
```

Para ver el reporte de cobertura en tu navegador:

```bash
make coverage-html
```

Las suites de proceso, carga y soak son opt-in porque tardan minutos:

```bash
make test-process   # test de drenaje con SIGTERM
make test-bench     # benchmarks de single item y merge
make test-load      # saturación, cola, timeouts y caída de browser
make test-soak      # soak de 30 minutos para fugas y reciclaje
```

Los tests levantan Redis y almacenamiento compatible con S3 en contenedores automáticamente, por lo que se requiere un runtime de contenedores (Docker o Podman). El renderizado real de PDFs también requiere Chromium instalado localmente; configura `CHROMIUM_BINARY_PATH` si el binario no está en `/usr/bin/chromium`. El propio harness configura sus variables de entorno, así que no hace falta un archivo `.env`.
