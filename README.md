# Image Processing Service

A backend service for uploading, transforming and serving images, in the style of Cloudinary. Users authenticate with JWTs, upload images to Amazon S3, apply transformations on demand, and retrieve them through time-limited presigned URLs.

Built as a solution to the [Image Processing Service](https://roadmap.sh/projects/image-processing-service) project on roadmap.sh.

---

## Features

- **Authentication** — registration, login, and JWT-protected endpoints
- **Upload** — multipart upload with content sniffing, format whitelisting and size limits
- **Transform** — resize, crop, rotate, flip, mirror, watermark, compress, format conversion, grayscale and sepia filters
- **Retrieve** — per-image and paginated list endpoints, each returning a presigned URL
- **Delete** — removes both the database record and the S3 object
- **Rate limiting** — transformations are capped per authenticated user

---

## Tech stack

| Concern | Choice |
| --- | --- |
| Language | Go 1.26 |
| HTTP | [Fiber v2](https://gofiber.io/) |
| Database | PostgreSQL via [GORM](https://gorm.io/) |
| Object storage | Amazon S3 ([aws-sdk-go-v2](https://github.com/aws/aws-sdk-go-v2)) |
| Image processing | [disintegration/imaging](https://github.com/disintegration/imaging) |
| Auth | [golang-jwt](https://github.com/golang-jwt/jwt) + bcrypt |

---

## Project structure

```
cmd/
  main.go                  Entry point: config, dependencies, graceful shutdown
internal/
  controller/              HTTP request handling and validation
  handler/                 Data access: Postgres and S3
  middleware/              JWT authentication
  models/                  GORM models
  routes/                  Route registration and rate limiting
  server/                  Fiber app config and the JSON error handler
  gorm/                    Database connection
  storage/                 S3 client and presigner
pkg/
  imageproc/               Image transformations (bytes in, bytes out)
  jwt/                     Token generation and validation
  bcrypt/                  Password hashing
```

The layering is deliberate: `controller` knows about HTTP, `handler` knows about storage, and `pkg/imageproc` knows about neither — it takes an `io.Reader` and returns bytes, so it can be tested without a server, a database or an AWS account.

---

## Setup

### 1. Prerequisites

- Go 1.26+
- A running PostgreSQL instance
- An AWS account with an S3 bucket

### 2. Create the S3 bucket

Create a bucket with **Block all public access enabled**. Objects are never public — access is granted through presigned URLs, so no bucket policy is needed.

Note the bucket's region. It is permanent, and a mismatch with `AWS_REGION` produces a `301 MovedPermanently` error that does not name the correct region.

### 3. Create an IAM user

Create an IAM user for the application and attach this policy, replacing `YOUR-BUCKET-NAME` in **both** ARNs:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ObjectAccess",
      "Effect": "Allow",
      "Action": ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"],
      "Resource": "arn:aws:s3:::YOUR-BUCKET-NAME/*"
    },
    {
      "Sid": "BucketAccess",
      "Effect": "Allow",
      "Action": ["s3:ListBucket"],
      "Resource": "arn:aws:s3:::YOUR-BUCKET-NAME"
    }
  ]
}
```

The two resources differ on purpose: object actions need the `/*` suffix, bucket-level actions do not. `s3:ListBucket` is required for the startup connectivity check.

Then create an access key for that user (**Security credentials → Create access key → Application running outside AWS**).

### 4. Configure the environment

Create a `.env` file in the project root:

```env
DB_HOST=localhost
DB_PORT=5432
DB_USER=postgres
DB_PASSWORD=your_password
DB_NAME=image_processing

JWT_SECRET=a_long_random_secret

AWS_REGION=eu-north-1
AWS_ACCESS_KEY_ID=AKIA...
AWS_SECRET_ACCESS_KEY=...
S3_BUCKET=your-bucket-name
S3_PRESIGN_TTL=15m
```

`AWS_REGION`, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` use the names the AWS SDK looks for by default, so no credential code is needed. Deploying to EC2, ECS or Lambda means removing them and attaching an IAM role instead — the application code does not change.

`.env` is gitignored. Never commit it.

### 5. Run

```bash
go mod download
cd cmd && go run .
```

The server listens on `:3010`. Tables are migrated automatically on boot.

At startup the service verifies the database connection and issues a `HeadBucket` call against S3, so invalid credentials, a missing bucket or a wrong region fail immediately with a clear message rather than on the first upload.

---

## API

All image endpoints require an `Authorization: Bearer <token>` header.

### Authentication

#### `POST /register`

Also available as `POST /users`.

```json
{
  "name": "John Doe",
  "email": "john@example.com",
  "password": "password123"
}
```

Password must be at least 8 characters. Returns `201` with the user object and a JWT. A duplicate email returns `409`.

```json
{
  "message": "User created successfully",
  "user": { "id": 1, "name": "John Doe", "email": "john@example.com" },
  "token": "eyJhbGciOi..."
}
```

#### `POST /login`

Also available as `POST /users/login`.

```json
{
  "email": "john@example.com",
  "password": "password123"
}
```

Returns `200` with the user object and a JWT. An unknown email and a wrong password both return `401` with the same message, so the endpoint cannot be used to discover which addresses are registered.

### Images

#### `POST /images`

Multipart form upload. Field name must be `image`.

```bash
curl -X POST http://localhost:3010/images \
  -H "Authorization: Bearer $TOKEN" \
  -F "image=@photo.jpg"
```

Accepts JPEG, PNG and WebP up to 10 MB. The content type is detected from the file's magic bytes, not from the client-supplied header or the filename.

```json
{
  "message": "Image uploaded successfully",
  "data": {
    "id": 1,
    "user_email": "john@example.com",
    "key": "users/john@example.com/cfc83dca-....png",
    "original_name": "photo.jpg",
    "content_type": "image/png",
    "size": 22636,
    "created_at": "2026-08-11T00:27:15Z",
    "url": "https://bucket.s3.region.amazonaws.com/...?X-Amz-Signature=..."
  }
}
```

#### `GET /images/:id`

Returns the image's metadata and a fresh presigned URL. Returns `404` if the image does not exist **or** belongs to another user.

#### `GET /images?page=1&limit=10`

Paginated list of the caller's images, newest first. `limit` defaults to 10 and is capped at 100.

```json
{
  "data": [ { "id": 1, "...": "...", "url": "https://..." } ],
  "meta": { "page": 1, "limit": 10, "total": 42 }
}
```

#### `POST /images/:id/transform`

Applies one or more transformations. **The stored image is replaced** — the original bytes are not recoverable.

```json
{
  "transformations": {
    "resize": { "width": 800, "height": 600 },
    "crop": { "width": 400, "height": 300, "x": 10, "y": 10 },
    "rotate": 90,
    "flip": true,
    "mirror": false,
    "format": "jpeg",
    "quality": 85,
    "filters": { "grayscale": false, "sepia": true },
    "watermark": { "image_id": 2, "position": "bottom-right", "opacity": 0.5 }
  }
}
```

Every field is optional; send only the ones you want. Returns the updated metadata and a new presigned URL.

Rate limited to **10 requests per minute per user**; exceeding it returns `429`.

#### `DELETE /images/:id`

Deletes the database record and the S3 object.

---

## Transformations

| Transformation | Field | Notes |
| --- | --- | --- |
| Resize | `resize.width`, `resize.height` | Either may be omitted to preserve the aspect ratio |
| Crop | `crop.{width,height,x,y}` | Coordinates refer to the original image; must be within bounds |
| Rotate | `rotate` | Degrees counter-clockwise; exposed corners are filled white |
| Flip | `flip` | Vertical, top to bottom |
| Mirror | `mirror` | Horizontal, left to right |
| Compress | `quality` | 1–100, JPEG output only |
| Format | `format` | `jpeg` or `png` |
| Filters | `filters.grayscale`, `filters.sepia` | Both may be combined |
| Watermark | `watermark.{image_id,position,opacity}` | Positions: `top-left`, `top-right`, `bottom-left`, `bottom-right`, `center` |

Operations are applied in a fixed order regardless of the order of keys in the request:

```
crop → resize → rotate → flip → mirror → filters → watermark → encode
```

Crop runs first because its coordinates refer to the original dimensions. The watermark is applied last so it is not rotated or filtered along with the base image, and it is scaled to at most one third of the base so it cannot obscure the picture. The watermark source must be another image owned by the same user.

---

## Design notes

**Private objects, presigned URLs.** The bucket blocks all public access. Every response mints a fresh URL signed with the service's credentials, valid for `S3_PRESIGN_TTL`. Signing is local HMAC computation — no network call, no cost — so URLs are generated per request and never stored.

**Ownership is enforced in the query.** Every image lookup filters on the authenticated user's email, so a request for someone else's image cannot return data. Those requests return `404` rather than `403`: a `403` would confirm that the ID exists.

**Object keys are generated, never derived from filenames.** Keys are `users/{email}/{uuid}{ext}`, with the extension taken from the sniffed content type. The uploaded filename is stored as metadata only, so it cannot influence the storage path.

**Guards against decompression bombs.** The image header is decoded first and rejected if the pixel count exceeds 50 million, before the full bitmap is allocated. A file-size limit alone cannot catch this — a small compressed file can expand into hundreds of megabytes.

**Errors are classified, not flattened.** Handlers distinguish "not found" from "the database is unreachable". Internal errors are logged server-side with context and returned to clients as a generic message, so bucket names and table structures do not leak.

---

## Limitations

- **WebP can be read but not written.** There is no pure-Go WebP encoder, so transforming a WebP requires specifying `"format": "jpeg"` or `"png"`.
- **Transformation replaces the original.** There is no history and no undo. Presigned URLs issued before a transformation remain valid and will serve the new image — the signature covers the key, not the content.
- **Transformations are synchronous.** Large images occupy a request goroutine for the duration; the rate limiter is what keeps this bounded.

## Possible improvements

- Cache transformed images to avoid repeated work
- Move transformations to a background worker via a message queue
- Serve images through a CDN
- Add a test suite

---

## Reference

Project brief: [roadmap.sh/projects/image-processing-service](https://roadmap.sh/projects/image-processing-service)
