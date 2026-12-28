package api

import (
	"net/http"
	"testing"
	"uuid"

	"github.com/oapi-codegen/runtime/types"
)

// TestIdempotencyKeyKeepsGivenKey kiểm khóa cho trước được trả nguyên.
func TestIdempotencyKeyKeepsGivenKey(t *testing.T) {
	given := types.UUID(uuid.MustParse("0193e5a0-0000-7000-8000-0000000000aa"))
	if got := idempotencyKey(&given); got != given {
		t.Errorf("idempotencyKey = %s, muốn %s", got, given)
	}
}

// TestIdempotencyKeyNilIsNewV4 kiểm không có khóa thì sinh UUIDv4 mới mỗi lần.
func TestIdempotencyKeyNilIsNewV4(t *testing.T) {
	first, second := idempotencyKey(nil), idempotencyKey(nil)
	if first[6]>>4 != 4 || second[6]>>4 != 4 {
		t.Errorf("khóa = %s, %s, muốn UUIDv4", first, second)
	}
	if first == second {
		t.Errorf("hai lần sinh cùng khóa %s", first)
	}
}

// TestIdempotencyKeySentToIdentity kiểm sáu thao tác ghi đều gửi header
// Idempotency-Key dạng UUIDv4 tới identity, hai request liên tiếp mang hai
// khóa khác nhau.
func TestIdempotencyKeySentToIdentity(t *testing.T) {
	cases := append([]staffWriteCase{
		{"sửa quyền", "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, "PUT /roles/warehouse/permissions"},
	}, staffWriteCases...)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			setRoleHandlers(e, &roleCapture{})
			var keys []string
			next := e.f.routes[tc.route]
			e.f.set(tc.route, func(w http.ResponseWriter, r *http.Request) {
				keys = append(keys, r.Header.Get("Idempotency-Key"))
				next(w, r)
			})
			cookie := withCookie(e.cookie(t, freshData()))
			for range 2 {
				res := e.do(t, tc.method, tc.path, tc.body, cookie)
				if res.StatusCode >= 300 {
					t.Fatalf("status = %d; body %s", res.StatusCode, readBody(t, res))
				}
			}
			if len(keys) != 2 {
				t.Fatalf("identity nhận %d request, muốn 2", len(keys))
			}
			for _, key := range keys {
				if id, err := uuid.Parse(key); err != nil || id[6]>>4 != 4 {
					t.Errorf("Idempotency-Key = %q, muốn UUIDv4", key)
				}
			}
			if keys[0] == keys[1] {
				t.Errorf("hai request mang cùng khóa %q", keys[0])
			}
		})
	}
}
