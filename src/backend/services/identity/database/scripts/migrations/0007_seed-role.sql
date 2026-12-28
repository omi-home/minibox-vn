-- Vai trò mẫu và chủ shop hiện có (L2). Ở L1 mọi tài khoản staff đều là
-- chủ shop nên giao owner toàn hệ thống cho tất cả; customer không giao gì.
-- UUID cố định để seed ổn định giữa các môi trường.

INSERT INTO role (id, code, name, description, limitation, position, version, created_at, updated_at) VALUES
    ('01900000-0000-7000-8000-000000000001', 'owner', 'Chủ shop', 'Cấu hình, phân quyền, duyệt, báo cáo', 'Thao tác nhạy cảm phải xác thực lại.', 1, 1, '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000002', 'sales', 'Bán hàng và CSKH', 'Tạo và xác nhận đơn, giải quyết yêu cầu', 'Không tự xác nhận tiền vào nếu không được cấp quyền.', 2, 1, '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000003', 'production', 'Điều phối sản xuất', 'Duyệt năng lực, farm, máy, mẻ in, tiến độ', 'Trong phạm vi farm được giao.', 3, 1, '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000004', 'warehouse', 'Nhân viên kho', 'Nhập, xuất, giữ hàng, điều chuyển, kiểm kê, đóng gói', 'Trong phạm vi kho được giao.', 4, 1, '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000005', 'qc', 'QC và bảo hành', 'Checklist, phân loại lỗi, xử lý bảo hành', 'Không tự chuyển hàng lỗi thành hàng bán được.', 5, 1, '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000006', 'purchasing', 'Mua hàng', 'Nhà cung cấp, đơn mua, nhận hàng, trả hàng', 'Duyệt theo hạn mức.', 6, 1, '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000007', 'finance', 'Tài chính', 'Thu chi, cọc, hoàn tiền, công nợ, COD, hóa đơn', 'Không sửa, xóa giao dịch đã ghi nhận.', 7, 1, '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000008', 'content', 'Nội dung', 'Sản phẩm, blog, media, bình luận', 'Xuất bản theo quyền và quy trình duyệt.', 8, 1, '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000009', 'technical', 'Kỹ thuật', 'Tích hợp, đồng bộ, lỗi, tác vụ nền', 'Mặc định không thu chi, không đọc toàn bộ dữ liệu cá nhân.', 9, 1, '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00');

INSERT INTO role_permission (id, role_id, permission_code, created_at, updated_at) VALUES
    ('01900000-0000-7000-8000-000000000101', '01900000-0000-7000-8000-000000000001', 'identity.staff.read', '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000102', '01900000-0000-7000-8000-000000000001', 'identity.staff.manage', '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000103', '01900000-0000-7000-8000-000000000001', 'identity.assignment.manage', '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000104', '01900000-0000-7000-8000-000000000001', 'identity.role.read', '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000105', '01900000-0000-7000-8000-000000000001', 'identity.role.manage', '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000106', '01900000-0000-7000-8000-000000000001', 'identity.audit.read', '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000107', '01900000-0000-7000-8000-000000000009', 'identity.staff.read', '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00'),
    ('01900000-0000-7000-8000-000000000108', '01900000-0000-7000-8000-000000000009', 'identity.audit.read', '2026-12-23 00:00:00+00', '2026-12-23 00:00:00+00');

-- UUID của phân công sinh xác định từ thứ tự tài khoản staff (bắt đầu ở đuôi 200),
-- để không phụ thuộc thứ tự chèn hay giá trị ngẫu nhiên.
WITH numbered AS (
    SELECT a.id AS account_id, row_number() OVER (ORDER BY a.id) AS rn
    FROM account a
    WHERE a.kind = 'staff'
)
INSERT INTO role_assignment (id, account_id, role_id, created_at, updated_at)
SELECT ('01900000-0000-7000-8000-' || lpad(to_hex(511 + rn), 12, '0'))::uuid
       , account_id
       , '01900000-0000-7000-8000-000000000001'
       , '2026-12-23 00:00:00+00'
       , '2026-12-23 00:00:00+00'
FROM numbered;
