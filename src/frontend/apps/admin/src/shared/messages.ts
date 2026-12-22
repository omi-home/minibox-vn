/** Chuỗi giao diện tiếng Việt của app admin (tạm thời; L4 thay bằng `localization`). */
export const messages = {
  appTitle: "Minibox Admin",
  error: {
    title: "Hệ thống tạm thời gián đoạn",
    description: "Không tải được trang. Thử lại sau ít phút.",
    retry: "Thử lại",
  },
  auth: {
    eyebrow: "Hệ thống vận hành Minibox",
    brandTitle: "Từ máy in đến tay khách hàng.",
    lead: "Mỗi chiếc hộp được theo dõi qua đơn hàng, sản xuất và kho trên cùng một hệ thống.",
    orders: "Đơn hàng, thanh toán, hoàn tiền và Minixu",
    production: "Farm máy in, BOM và lệnh sản xuất",
    warehouse: "Tồn kho, kiểm tra chất lượng và giao hàng",
    notice: "Chỉ dành cho nhân viên Minibox.",
    footer: (year: number) => `© ${year} Minibox · Cần hỗ trợ? Liên hệ quản trị hệ thống.`,
    loginTitle: "Đăng nhập",
    loginDescription: "Dùng tài khoản nhân viên Minibox.",
    email: "Email",
    password: "Mật khẩu",
    submit: "Đăng nhập",
    activated: "Đã đặt mật khẩu. Hãy đăng nhập.",
    invalidCredentials: "Email hoặc mật khẩu không đúng.",
    unavailable: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.",
  },
  shell: {
    home: "Tổng quan",
    greeting: (displayName: string) => `Xin chào, ${displayName}`,
    signOut: "Đăng xuất",
    signOutFailedTitle: "Chưa đăng xuất được",
    signOutFailedDescription: "Kiểm tra kết nối rồi thử lại.",
  },
} as const;
