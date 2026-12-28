import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QRCodeSVG } from "qrcode.react";
import { StrictMode } from "react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { MfaSetup } from "./MfaSetup";

const router = { replace: vi.fn(), refresh: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));

const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => vi.stubGlobal("fetch", fetchMock));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
  router.replace.mockReset();
});

const SECRET = "JBSWY3DPEHPK3PXPKRSXG5CTMVRXEZLU";
const URI = `otpauth://totp/Minibox:anh.duc%40minibox.vn?secret=${SECRET}&issuer=Minibox`;
const CODES = ["7KQ2-M9XD", "R4TN-8WPA"];
const QR_NAME = "Mã QR để thêm tài khoản vào ứng dụng xác thực";

const enrolled = () => Response.json({ secret: SECRET, otpauthUri: URI });
const problem = (status: number, code: string) =>
  Response.json({ code }, { status, headers: { "content-type": "application/problem+json" } });

const requests = () => fetchMock.mock.calls.map(([input]) => input as Request);
const paths = () => requests().map((r) => `${r.method} ${new URL(r.url).pathname}`);

const submit = async (code = "123456") => {
  fireEvent.change(await screen.findByLabelText(/Mã xác thực/), { target: { value: code } });
  fireEvent.click(screen.getByRole("button", { name: "Bật xác thực hai lớp" }));
};

test("gọi enroll đúng một lần dù StrictMode", async () => {
  fetchMock.mockImplementation(async () => enrolled());
  render(
    <StrictMode>
      <MfaSetup />
    </StrictMode>,
  );
  await screen.findByRole("img", { name: QR_NAME });
  expect(paths()).toEqual(["POST /api/auth/mfa/enroll"]);
});

test("hiện QR của otpauthUri, đen trên nền trắng, và khóa nhập tay nhóm 4 ký tự", async () => {
  fetchMock.mockResolvedValueOnce(enrolled());
  render(<MfaSetup />);
  expect(screen.getByRole("status", { name: "Đang tạo mã QR" })).toBeTruthy();
  const qr = await screen.findByRole("img", { name: QR_NAME });
  const expected = render(<QRCodeSVG value={URI} size={144} marginSize={0} title={QR_NAME} />).container.querySelector("svg")!;
  expect(qr.innerHTML).toBe(expected.innerHTML);
  expect([...qr.querySelectorAll("path")].map((p) => p.getAttribute("fill"))).toEqual(["#FFFFFF", "#000000"]);
  expect(qr.parentElement!.className).toContain("bg-white");
  expect(screen.getByText("JBSW Y3DP EHPK 3PXP KRSX G5CT MVRX EZLU")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Dùng mã khôi phục" })).toBeNull();
});

test("mã đúng thì sang bước 2 và hiện mã khôi phục", async () => {
  fetchMock.mockResolvedValueOnce(enrolled()).mockResolvedValueOnce(Response.json({ recoveryCodes: CODES }));
  render(<MfaSetup />);
  await submit();
  const list = await screen.findByRole("list", { name: "Mã khôi phục" });
  expect(within(list).getAllByRole("listitem").map((li) => li.textContent)).toEqual(CODES);
  expect(screen.queryByRole("img", { name: QR_NAME })).toBeNull();
  expect(screen.getByRole("listitem", { current: "step" }).textContent).toContain("Lưu mã khôi phục");
  expect(screen.getByRole("button", { name: "Vào trang quản trị" }).getAttribute("disabled")).not.toBeNull();
  expect(paths()).toEqual(["POST /api/auth/mfa/enroll", "POST /api/auth/mfa/confirm"]);
  expect(await requests()[1]!.json()).toEqual({ code: "123456" });
  expect(router.replace).not.toHaveBeenCalled();
});

test("mã sai: hiện lỗi dưới ô và vẫn ở bước 1", async () => {
  fetchMock.mockResolvedValueOnce(enrolled()).mockResolvedValueOnce(problem(400, "mfa_code_invalid"));
  render(<MfaSetup />);
  await submit();
  expect(await screen.findByText("Mã không đúng hoặc đã dùng. Hãy nhập mã khác.")).toBeTruthy();
  expect(screen.getByRole("img", { name: QR_NAME })).toBeTruthy();
  expect(screen.queryByRole("list", { name: "Mã khôi phục" })).toBeNull();
  expect(router.replace).not.toHaveBeenCalled();
});

test.each([
  ["problem", () => Promise.resolve(problem(503, "service_unavailable"))],
  ["mất mạng", () => Promise.reject(new TypeError("offline"))],
])("enroll lỗi (%s): câu lỗi và nút Thử lại gọi lại enroll", async (_, fail) => {
  fetchMock.mockImplementationOnce(fail).mockResolvedValueOnce(enrolled());
  render(<MfaSetup />);
  expect(await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.")).toBeTruthy();
  expect(screen.queryByLabelText(/Mã xác thực/)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Thử lại" }));
  expect(screen.queryByRole("button", { name: "Thử lại" })).toBeNull();
  expect(await screen.findByRole("img", { name: QR_NAME })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Thử lại" })).toBeNull();
  expect(paths()).toEqual(["POST /api/auth/mfa/enroll", "POST /api/auth/mfa/enroll"]);
  expect(router.replace).not.toHaveBeenCalled();
});

test("enroll trả mã lỗi đã biết thì hiện đúng câu của mã đó", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "session_expired"));
  render(<MfaSetup />);
  expect(await screen.findByText("Phiên đăng nhập đã hết hạn. Hãy đăng nhập lại.")).toBeTruthy();
});

test("enroll mfa_already_enabled thì về /mfa", async () => {
  fetchMock.mockResolvedValueOnce(problem(409, "mfa_already_enabled"));
  render(<MfaSetup />);
  await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/mfa"));
  expect(screen.queryByRole("button", { name: "Thử lại" })).toBeNull();
});

test("confirm mfa_already_enabled (đã bật ở tab khác) thì về /mfa", async () => {
  fetchMock.mockResolvedValueOnce(enrolled()).mockResolvedValueOnce(problem(409, "mfa_already_enabled"));
  render(<MfaSetup />);
  await submit();
  await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/mfa"));
});

test("confirm mất mạng: câu hệ thống gián đoạn, vẫn ở bước 1", async () => {
  fetchMock.mockResolvedValueOnce(enrolled()).mockRejectedValueOnce(new TypeError("offline"));
  render(<MfaSetup />);
  await submit();
  expect(await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.")).toBeTruthy();
  expect(screen.getByRole("img", { name: QR_NAME })).toBeTruthy();
  expect(screen.queryByRole("list", { name: "Mã khôi phục" })).toBeNull();
  expect(router.replace).not.toHaveBeenCalled();
});
