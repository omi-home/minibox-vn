package api

import (
	"uuid"

	"github.com/oapi-codegen/runtime/types"
)

// idempotencyKey trả *given, hoặc một UUIDv4 mới khi given là nil.
func idempotencyKey(given *types.UUID) types.UUID {
	if given != nil {
		return *given
	}
	return types.UUID(uuid.NewV4())
}
