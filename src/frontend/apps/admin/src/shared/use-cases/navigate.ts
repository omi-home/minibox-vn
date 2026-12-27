/**
 * Chuyển sang `href` bằng cách tải lại cả trang. Dùng khi router của Next giữ cache cũ (ví dụ 307 của `/` tới `/mfa/setup`),
 * vì điều hướng phía client sẽ đi lại đích đã cache thay vì hỏi server.
 *
 * @param href - Đường dẫn trong ứng dụng cần mở.
 */
export const navigateFullPage = (href: string) => {
  window.location.replace(href);
};
