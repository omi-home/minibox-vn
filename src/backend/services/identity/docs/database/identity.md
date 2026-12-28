# Cơ sở dữ liệu `identity`

Schema `identity`, chủ là `identity_migrator`; service chạy bằng `identity_app` (chỉ DML).
Trạng thái đích nằm ở `database/tables/`, migration ở `database/scripts/migrations/`;
test `AssertState` so hai bên bằng `pg_dump --schema-only`.

Quy ước: khóa chính UUIDv7 do Go sinh, thời gian `timestamptz`, mọi khóa ngoại có index.

```mermaid
erDiagram
    account ||--o{ activation_token : "kích hoạt"
    account ||--o{ refresh_session : "đăng nhập"
    refresh_session ||--o{ refresh_token : "xoay vòng"
    account ||--o| totp_credential : "xác thực TOTP"
    account ||--o{ recovery_code : "khôi phục"
    account ||--o{ idempotency_key : "chống trùng"
    account |o--o{ audit_log : "thực hiện"
    attempt_limit
    outbox
    role ||--o{ role_permission : "có quyền"
    account ||--o{ role_assignment : "được giao"
    role ||--o{ role_assignment : "được giao"
    role_assignment ||--o{ role_assignment_scope : "giới hạn phạm vi"
```

## `account`

Tài khoản của khách hàng hoặc nhân viên.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `kind` | text | `customer` hoặc `staff` (CHECK) |
| `email` | text | email như đã nhập |
| `email_normalized` | text | duy nhất |
| `username` | text null | duy nhất |
| `display_name` | text | tên hiển thị |
| `password_hash` | text null | null khi chưa kích hoạt |
| `status` | text | `pending`, `active` hoặc `locked` (CHECK) |
| `version` | integer | khóa lạc quan, mặc định 1 |
| `created_at`, `updated_at` | timestamptz | |

## `activation_token`

Token kích hoạt dùng một lần; chỉ lưu SHA-256.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `account_id` | uuid | khóa ngoại tới `account` |
| `token_hash` | text | duy nhất |
| `expires_at` | timestamptz | |
| `used_at` | timestamptz null | null khi chưa dùng |
| `created_at`, `updated_at` | timestamptz | |

## `refresh_session`

Phiên đăng nhập. `authenticated_at` và `last_refreshed_at` phục vụ hạn tối đa và hạn không hoạt động.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `account_id` | uuid | khóa ngoại tới `account` |
| `authenticated_at` | timestamptz | lúc xác thực bằng mật khẩu |
| `last_refreshed_at` | timestamptz | lần làm mới gần nhất |
| `expires_at` | timestamptz | hạn tuyệt đối |
| `revoked_at` | timestamptz null | null khi còn hiệu lực |
| `created_at`, `updated_at` | timestamptz | |
| `authentication_methods` | text[] | phương thức xác thực của phiên (pwd, mfa); mặc định `{pwd}` |

## `refresh_token`

Refresh token dùng một lần trong một phiên; chỉ lưu SHA-256.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `session_id` | uuid | khóa ngoại tới `refresh_session` |
| `token_hash` | text | duy nhất |
| `used_at` | timestamptz null | null khi chưa đổi |
| `created_at`, `updated_at` | timestamptz | |

## `totp_credential`

Thông tin TOTP của tài khoản, mỗi tài khoản tối đa một.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `account_id` | uuid | khóa ngoại tới `account`, duy nhất |
| `secret_ciphertext` | bytea | secret đã mã hóa |
| `confirmed_at` | timestamptz null | null khi chưa xác nhận |
| `last_used_step` | bigint null | bước của mã dùng gần nhất |
| `created_at`, `updated_at` | timestamptz | |

## `recovery_code`

Mã khôi phục dùng một lần; chỉ lưu băm.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `account_id` | uuid | khóa ngoại tới `account` |
| `code_hash` | text | duy nhất theo `account_id` |
| `used_at` | timestamptz null | null khi chưa dùng |
| `created_at`, `updated_at` | timestamptz | |

## `attempt_limit`

Bộ đếm lần thử sai theo đối tượng, để khóa tạm khi sai quá nhiều lần. `subject` không bao giờ chứa email hay IP dạng gốc.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `subject` | text | đối tượng đếm, duy nhất; không chứa email hay IP dạng gốc |
| `failure_count` | integer | số lần thử sai liên tiếp, không âm (CHECK) |
| `last_failed_at` | timestamptz | lần thử sai gần nhất; có index để dọn các dòng đã hết hạn |
| `locked_until` | timestamptz null | hết khóa tạm; null khi không khóa |
| `created_at`, `updated_at` | timestamptz | |

## `audit_log`

Nhật ký thay đổi, chỉ ghi thêm; role app không được sửa hay xóa dòng đã ghi.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `actor_account_id` | uuid null | người thực hiện, khóa ngoại tới `account`; null khi không có người thực hiện |
| `actor_name` | text null | tên hiển thị của người thực hiện tại thời điểm ghi |
| `action` | text | mã thao tác, ví dụ `staff_locked` |
| `target_kind` | text | loại của đối tượng bị tác động, ví dụ `account` hoặc `role` |
| `target_id` | uuid | định danh của đối tượng bị tác động |
| `target_name` | text | tên hiển thị của đối tượng bị tác động tại thời điểm ghi |
| `before_values` | text[] | giá trị trước khi đổi; mặc định `{}` |
| `after_values` | text[] | giá trị sau khi đổi; mặc định `{}` |
| `trace_id` | text null | trace của request gây ra thay đổi |
| `created_at`, `updated_at` | timestamptz | |

## `role`

Vai trò nhân viên với tập quyền của nó.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `code` | text | mã vai trò, duy nhất |
| `name` | text | tên hiển thị của vai trò |
| `description` | text | mô tả công việc của vai trò |
| `limitation` | text | giới hạn của vai trò |
| `position` | integer | vị trí sắp xếp khi liệt kê |
| `version` | integer | khóa lạc quan, mặc định 1 |
| `created_at`, `updated_at` | timestamptz | |

## `role_permission`

Quyền của một vai trò.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `role_id` | uuid | khóa ngoại tới `role` |
| `permission_code` | text | mã quyền, duy nhất theo `role_id` |
| `created_at`, `updated_at` | timestamptz | |

## `role_assignment`

Phân công vai trò cho tài khoản.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `account_id` | uuid | khóa ngoại tới `account` |
| `role_id` | uuid | khóa ngoại tới `role`, duy nhất theo `account_id` |
| `created_at`, `updated_at` | timestamptz | |

Dữ liệu mẫu ở `0007_seed-role.sql` tạo 9 vai trò nhân viên theo thứ tự
`owner`, `sales`, `production`, `warehouse`, `qc`, `purchasing`, `finance`,
`content`, `technical`. `owner` có đủ 6 quyền của identity (`identity.staff.read`,
`identity.staff.manage`, `identity.assignment.manage`, `identity.role.read`,
`identity.role.manage`, `identity.audit.read`); `technical` có
`identity.staff.read` và `identity.audit.read`; các vai trò còn lại chưa có quyền.
Mọi tài khoản `staff` hiện có được giao `owner` toàn hệ thống (không có dòng
scope); tài khoản `customer` không được giao vai trò nào.

## `role_assignment_scope`

Phạm vi farm hoặc kho của một phân công; không có dòng nghĩa là toàn hệ thống.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `role_assignment_id` | uuid | khóa ngoại tới `role_assignment`, xóa theo phân công |
| `kind` | text | `farm` hoặc `warehouse` (CHECK) |
| `code` | text | mã trang trại hoặc kho, duy nhất theo phân công và loại |
| `created_at`, `updated_at` | timestamptz | |

## `idempotency_key`

Khóa chống trùng của các thao tác ghi, riêng theo từng tài khoản. Role app được xóa dòng để dọn khóa quá hạn.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `account_id` | uuid | khóa ngoại tới `account` |
| `request_key` | uuid | giá trị `Idempotency-Key`, duy nhất theo `account_id` |
| `request_hash` | bytea | băm của nội dung gửi lên |
| `response_body` | jsonb null | nội dung trả về của lần đầu; null khi không lưu |
| `created_at`, `updated_at` | timestamptz | `created_at` có index để dọn khóa quá hạn |

## `outbox`

Sự kiện chờ phát, ghi trong cùng transaction với dữ liệu tạo ra nó. `id` cũng là message id gửi sang broker. Role app được sửa và xóa dòng để đánh dấu đã gửi và dọn dòng quá hạn.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính, cũng là message id |
| `event_name` | text | tên sự kiện, ví dụ `identity.AccountRegistered.v1` |
| `body` | jsonb | nội dung sự kiện |
| `traceparent` | text | trace của request tạo ra sự kiện |
| `attempt_count` | integer | số lần gửi thất bại, mặc định 0, không âm (CHECK) |
| `next_attempt_at` | timestamptz | thời điểm đến hạn thử gửi; relay đọc dòng chưa gửi theo `id`, có index `ix_outbox_id_unsent` trên các dòng chưa gửi (`sent_at IS NULL`) |
| `sent_at` | timestamptz null | lúc broker xác nhận; null khi chưa gửi; có index trên các dòng đã gửi để dọn quá hạn |
| `created_at`, `updated_at` | timestamptz | |
