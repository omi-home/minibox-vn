import { toast } from "@minibox/ui";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { StepUpProvider } from "@/features/auth/StepUpProvider";
import { StaffActions } from "./StaffActions";

// Radix đo nút radio bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const router = { refresh: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
// Hàng đợi toast là biến toàn cục của module: mock để mỗi ca chỉ thấy toast của chính nó.
vi.mock("@minibox/ui", async (importOriginal) => ({ ...(await importOriginal<typeof import("@minibox/ui")>()), toast: vi.fn() }));

const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => vi.stubGlobal("fetch", fetchMock));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
  vi.mocked(toast).mockReset();
  router.refresh.mockReset();
});

const url = "https://admin.minibox.test/activate#token=tok-anh";
const ok = () => new Response(null, { status: 204 });
const issued = () => Response.json({ activationUrl: url });
const problem = (status: number, code: string) => Response.json({ code }, { status, headers: { "content-type": "application/problem+json" } });
const request = async (call: number) => {
  const req = fetchMock.mock.calls[call]![0] as Request;
  return [req.method, new URL(req.url).pathname];
};

const mount = (status: "pending" | "active" | "locked", lastActiveOwner = false) =>
  render(
    <StepUpProvider>
      <StaffActions staff={{ id: "nv-7", displayName: "Đức Ánh", status, lastActiveOwner }} />
    </StepUpProvider>,
  );

const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const confirm = (label: string) => fireEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: label }));

test("khóa: hỏi xác nhận, gửi lệnh, toast và tải lại dữ liệu", async () => {
  fetchMock.mockResolvedValueOnce(ok());
  mount("active");
  click("Khóa tài khoản");
  const dialog = await screen.findByRole("alertdialog", { name: "Khóa tài khoản Đức Ánh?" });
  expect(within(dialog).getByText("Người này bị đăng xuất khỏi mọi thiết bị trong 5 phút và không đăng nhập lại được cho tới khi bạn mở khóa.")).toBeTruthy();
  expect(fetchMock).not.toHaveBeenCalled();
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã khóa Đức Ánh" }));
  expect(await request(0)).toEqual(["POST", "/api/staff/nv-7/lock"]);
  expect(router.refresh).toHaveBeenCalledTimes(1);
});

test("chủ shop hoạt động cuối cùng: không có nút, có câu giải thích", () => {
  mount("active", true);
  expect(screen.queryByRole("button", { name: "Khóa tài khoản" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Cấp lại link kích hoạt" })).toBeNull();
  expect(screen.getByText("Đây là chủ shop duy nhất đang hoạt động nên không khóa hoặc gỡ vai trò được. Giao vai trò Chủ shop cho người khác trước.")).toBeTruthy();
});

test("tài khoản đã khóa: chỉ có nút mở khóa, mở xong thì toast và tải lại", async () => {
  fetchMock.mockResolvedValueOnce(ok());
  mount("locked");
  expect(screen.queryByRole("button", { name: "Khóa tài khoản" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Cấp lại link kích hoạt" })).toBeNull();
  click("Mở khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã mở khóa Đức Ánh" }));
  expect(await request(0)).toEqual(["POST", "/api/staff/nv-7/unlock"]);
  expect(router.refresh).toHaveBeenCalledTimes(1);
});

test.each([
  ["pending", "Link cũ sẽ hết hiệu lực ngay."],
  ["active", "Người này bị đăng xuất khỏi mọi thiết bị, phải đặt lại mật khẩu và xác thực hai lớp."],
] as const)("cấp lại link (%s): hỏi xác nhận rồi mở hộp thoại link, không phải link mới tạo", async (status, description) => {
  fetchMock.mockResolvedValueOnce(issued());
  mount(status);
  click("Cấp lại link kích hoạt");
  expect(await screen.findByText(description)).toBeTruthy();
  confirm("Cấp link mới");
  expect(await screen.findByRole("dialog", { name: "Link mới cho Đức Ánh" })).toBeTruthy();
  expect(screen.getByText(url)).toBeTruthy();
  expect(await request(0)).toEqual(["POST", "/api/staff/nv-7/activation-link"]);
  expect(router.refresh).toHaveBeenCalledTimes(1);
});

test("privilege_exceeded: toast lỗi, không tải lại", async () => {
  fetchMock.mockResolvedValueOnce(problem(403, "privilege_exceeded"));
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Thao tác này vượt quá quyền của bạn. Hãy nhờ người có quyền cao hơn thực hiện." }));
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(router.refresh).not.toHaveBeenCalled();
});

test("mất mạng: toast chung, không tải lại", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed"));
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." }));
  expect(router.refresh).not.toHaveBeenCalled();
});

test("step_up_required: xác thực lại rồi gửi lại đúng một lần", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok());
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.change(screen.getByLabelText(/Mã xác thực/), { target: { value: "123456" } });
  fireEvent.click(screen.getByRole("button", { name: "Xác thực và tiếp tục" }));
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã khóa Đức Ánh" }));
  expect([await request(0), await request(1), await request(2)]).toEqual([
    ["POST", "/api/staff/nv-7/lock"],
    ["POST", "/api/auth/mfa/verify"],
    ["POST", "/api/staff/nv-7/lock"],
  ]);
});

test("đóng hộp thoại xác thực: không gửi lại, không toast, không tải lại", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required"));
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.click(screen.getByRole("button", { name: "Đóng" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Xác thực lại" })).toBeNull());
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(toast).not.toHaveBeenCalled();
  expect(router.refresh).not.toHaveBeenCalled();
});
