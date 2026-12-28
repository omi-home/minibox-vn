package idempotency

import (
	"context"
	"fmt"

	"minibox/pkg/uow"
)

// purgeKey xóa khóa đã quá 24 giờ; dùng created_at làm mốc như khi giữ khóa.
const purgeKey = `DELETE FROM idempotency_key
	WHERE created_at < now() - interval '24 hours'`

// Purge xóa khóa có created_at cũ hơn 24 giờ. Dọn chạy trong một transaction
// riêng qua uow của Store, nên lỗi thì không xóa nửa chừng.
func (s *Store) Purge(ctx context.Context) error {
	if err := s.tx.Do(ctx, func(ctx context.Context) error {
		if _, err := uow.Tx(ctx).Exec(ctx, purgeKey); err != nil {
			return fmt.Errorf("idempotency: dọn khóa quá hạn: %w", err)
		}
		return nil
	}); err != nil {
		return err
	}
	return nil
}
