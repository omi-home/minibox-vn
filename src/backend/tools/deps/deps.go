//go:build deps

// Package deps giữ các thư viện của kế hoạch trong go.mod cho tới khi code dùng đến.
package deps

import (
	_ "github.com/getkin/kin-openapi/openapi3"
	_ "github.com/golang-jwt/jwt/v5"
	_ "github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/oapi-codegen/nethttp-middleware"
	_ "github.com/oapi-codegen/runtime"
	_ "golang.org/x/crypto/argon2"
	_ "golang.org/x/sync/semaphore"
	_ "golang.org/x/sync/singleflight"
)
