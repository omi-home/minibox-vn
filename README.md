# Minibox

Website thương mại điện tử của Minibox: sản phẩm in 3D có sẵn, hàng in theo mẫu và file số.

## Môi trường dev

Cần Docker (có Compose v2) và Node. Một lệnh dựng image rồi dựng cả stack:

```sh
node scripts/dev.mjs            # = up: dựng image, PostgreSQL, bootstrap, migrate, các service
node scripts/dev.mjs create-owner <email>   # in link kích hoạt chủ shop
node scripts/dev.mjs down       # dừng stack, giữ dữ liệu
node scripts/dev.mjs reset      # xóa stack và dữ liệu của project minibox-vn-dev (hỏi trước; --yes để bỏ qua)
```

- Admin: http://localhost:3101
- PostgreSQL: `127.0.0.1:5433`, database `minibox`. Mật khẩu ở `deploy/dev/secrets/`.

Cổng chỉ mở trên `127.0.0.1`. Secret (mật khẩu role, khóa ký JWT, khóa phiên admin, khóa mã hóa MFA) được tạo một lần
trong `deploy/dev/secrets/`, không commit, và gắn vào container bằng Docker secret. Bước nào chưa khỏe
sau 3 phút thì lệnh in log của stack và thoát 1. Đổi tag image hay issuer: chép `deploy/dev/.env.example`
thành `deploy/dev/.env`.

## Nhánh

- `develop`: nhánh phát triển.
- `main`: bản phát hành, chỉ nhận thay đổi qua PR từ `develop`.
