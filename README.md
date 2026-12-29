# Minibox

Website thương mại điện tử của Minibox: sản phẩm in 3D có sẵn, hàng in theo mẫu và file số.

## Môi trường dev

Cần Docker (có Compose v2) và Node. Một lệnh dựng image rồi dựng cả stack:

```sh
node scripts/dev.mjs            # = up: dựng image, PostgreSQL, bootstrap, migrate, RabbitMQ, provision, các service
node scripts/dev.mjs create-owner <email>   # in link kích hoạt chủ shop
node scripts/dev.mjs down       # dừng stack, giữ dữ liệu
node scripts/dev.mjs reset      # xóa stack và dữ liệu của project minibox-vn-dev (hỏi trước; --yes để bỏ qua; gồm cả volume rabbitmq-data)
```

- Admin: http://localhost:3101
- PostgreSQL: `127.0.0.1:5433`, database `minibox`. Mật khẩu ở `deploy/dev/secrets/`.
- RabbitMQ: AMQP `127.0.0.1:5673`, trang quản trị http://127.0.0.1:15673. User quản trị `minibox-admin`;
  mật khẩu ở `deploy/dev/secrets/rabbitmq.admin.password` (mật khẩu của từng service ở
  `rabbitmq.<service>.password` cùng thư mục).

Cổng chỉ mở trên `127.0.0.1`. Secret (mật khẩu role, khóa ký JWT, khóa phiên admin, khóa mã hóa MFA,
mật khẩu RabbitMQ) được tạo một lần trong `deploy/dev/secrets/`, không commit, và gắn vào container
bằng Docker secret. Bước nào chưa khỏe sau 3 phút thì lệnh in log của stack và thoát 1. Đổi tag image
hay issuer: chép `deploy/dev/.env.example` thành `deploy/dev/.env`.

## Nhóm test `rabbitmq`

Chạy các test Go mang build tag `rabbitmq` (nối RabbitMQ thật) bằng `node scripts/test.mjs rabbitmq`.
Chưa có `TEST_RABBITMQ_URL` hoặc `TEST_DATABASE_URL` thì lệnh tự dựng container tạm trên
`127.0.0.1` ở cổng ngẫu nhiên và luôn xóa container đã dựng khi xong. Không có Docker,
container không sẵn sàng sau 60 giây, hoặc không có test nào đều làm lệnh thoát khác 0 kèm câu nêu lý do.

## Tạo service mới

Từ `src/backend`, chép mẫu `templates/service` thành service mới và tạo
`contracts/openapi/<svc>.yaml` tại gốc repo:

```sh
cd src/backend
go run ./tools/newservice -n <svc>
```

Tên phải khớp `^[a-z][a-z0-9_]*$` và không trùng từ khóa Go; tên sai hoặc
service/hợp đồng đã tồn tại thì báo lỗi và không tạo file nào. Lệnh chạy
`go generate` cho service mới rồi in các bước còn phải làm tay: khai trong
Compose, thêm vào `RABBITMQ_SERVICES`, viết JSON Schema cho sự kiện, thêm
`<svc>.item.read`, `<svc>.item.manage` vào danh mục quyền của `identity`
(`services/identity/internal/domain/permission.go`) và vào vai trò bằng một
migration mới của `identity`, và (thêm vào `bootstrap.sql` cùng `run.mjs`
khi tên chưa có trong 12 service).

## Nhánh

- `develop`: nhánh phát triển.
- `main`: bản phát hành, chỉ nhận thay đổi qua PR từ `develop`.
