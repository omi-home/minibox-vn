# Cơ sở dữ liệu `sample`

Schema `sample`, chủ là `sample_migrator`; service chạy bằng `sample_app` (chỉ DML).
Trạng thái đích nằm ở `database/tables/`, migration ở `database/scripts/migrations/`;
test `AssertState` so hai bên bằng `pg_dump --schema-only`.

Service mẫu là mẫu chép từ `identity`. Các bảng `audit_log`, `idempotency_key`,
`outbox` giống `identity` nhưng không có khóa ngoại tới `account`, vì tài khoản
nằm ở schema khác; comment của các cột liên quan ghi đúng khuôn
`not a foreign key: <lý do>` để omi-lint nhận.

Quy ước: khóa chính UUIDv7 do Go sinh, thời gian `timestamptz`, mọi khóa ngoại có index.

```mermaid
erDiagram
    sample_item
    audit_log
    idempotency_key
    outbox
    inbox
    known_account
```

## `sample_item`

Mặt hàng mẫu của service mẫu, để mẫu có một đường đi ghi và đọc thật qua DB.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `name` | text | tên mặt hàng mẫu, từ 1 đến 100 ký tự (CHECK) |
| `version` | integer | khóa lạc quan, mặc định 1 |
| `created_at`, `updated_at` | timestamptz | |

## `audit_log`

Nhật ký thay đổi, chỉ ghi thêm; `sample_app` không được sửa hay xóa dòng đã ghi
(`42501`).

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `actor_account_id` | uuid null | người thực hiện; không có khóa ngoại vì tài khoản nằm ở schema khác; null khi không có người thực hiện |
| `actor_name` | text null | tên hiển thị của người thực hiện tại thời điểm ghi |
| `action` | text | mã thao tác, ví dụ `sample_item_created` |
| `target_kind` | text | loại của đối tượng bị tác động, ví dụ `sample_item` hoặc `known_account` |
| `target_id` | uuid | định danh của đối tượng bị tác động; không có khóa ngoại vì đối tượng có thể nằm ở schema khác |
| `target_name` | text | tên hiển thị của đối tượng bị tác động tại thời điểm ghi |
| `before_values` | text[] | giá trị trước khi đổi; mặc định `{}` |
| `after_values` | text[] | giá trị sau khi đổi; mặc định `{}` |
| `trace_id` | text null | trace của request gây ra thay đổi |
| `created_at`, `updated_at` | timestamptz | `created_at` có index cùng `id` |

## `idempotency_key`

Khóa chống trùng của các thao tác ghi, riêng theo từng tài khoản. Role app được
xóa dòng để dọn khóa quá hạn. Giống `identity` nhưng `account_id` không có khóa
ngoại vì tài khoản nằm ở schema khác.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính |
| `account_id` | uuid | tài khoản gửi yêu cầu; không có khóa ngoại vì tài khoản nằm ở schema khác |
| `request_key` | uuid | giá trị `Idempotency-Key`, duy nhất theo `account_id` |
| `request_hash` | bytea | băm của nội dung gửi lên |
| `response_body` | jsonb null | nội dung trả về của lần đầu; null khi không lưu |
| `created_at`, `updated_at` | timestamptz | `created_at` có index để dọn khóa quá hạn |

## `outbox`

Sự kiện chờ phát, ghi trong cùng transaction với dữ liệu tạo ra nó. `id` cũng là
message id gửi sang broker. Role app được sửa và xóa dòng để đánh dấu đã gửi và
dọn dòng quá hạn.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính, cũng là message id |
| `event_name` | text | tên sự kiện, ví dụ `sample.SampleItemCreated.v1` |
| `body` | jsonb | nội dung sự kiện |
| `traceparent` | text | trace của request tạo ra sự kiện |
| `attempt_count` | integer | số lần gửi thất bại, mặc định 0, không âm (CHECK) |
| `next_attempt_at` | timestamptz | thời điểm đến hạn thử gửi; relay đọc dòng chưa gửi theo `id`, có index `ix_outbox_id_unsent` trên các dòng chưa gửi (`sent_at IS NULL`) |
| `sent_at` | timestamptz null | lúc broker xác nhận; null khi chưa gửi; có index trên các dòng đã gửi để dọn quá hạn |
| `created_at`, `updated_at` | timestamptz | |

## `inbox`

Message id đã xử lý, để phía nhận khử trùng: `id` là message id của broker,
cùng transaction với kết quả xử lý; gửi lại cùng id thì bỏ qua.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính, là message id |
| `event_name` | text | tên sự kiện đã nhận, ví dụ `identity.AccountRegistered.v1` |
| `created_at`, `updated_at` | timestamptz | `created_at` có index để dọn dòng quá hạn |

## `known_account`

Tài khoản đã biết qua sự kiện `identity.AccountRegistered.v1`, lưu lại để mẫu
dùng mà không cần đọc schema `identity`.

| Cột | Kiểu | Ghi chú |
|---|---|---|
| `id` | uuid | khóa chính; id tài khoản từ sự kiện, không có khóa ngoại vì tài khoản nằm ở schema khác |
| `kind` | text | `customer` hoặc `staff` (CHECK) |
| `registered_at` | timestamptz | thời điểm đăng ký tài khoản trong sự kiện |
| `created_at`, `updated_at` | timestamptz | |
