import { toast } from "@minibox/ui";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { StepUpProvider } from "@/features/auth/components/StepUpProvider";
import { EditAssignments } from "./EditAssignments";
import type { StaffProfile } from "./StaffDetail";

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

const staff: StaffProfile = {
  id: "nv-anh",
  displayName: "Đỗ Ánh",
  email: "anh@minibox.test",
  status: "active",
  mfaEnabled: true,
  version: 7,
  assignments: [
    { roleCode: "warehouse", roleName: "Nhân viên kho", farms: [], warehouses: ["kho-hn", "kho-hcm"] },
    { roleCode: "production", roleName: "Điều phối sản xuất", farms: ["farm-01"], warehouses: [] },
  ],
};
const roles = [
  { code: "warehouse", name: "Nhân viên kho" },
  { code: "production", name: "Điều phối sản xuất" },
  { code: "sales", name: "Bán hàng và CSKH" },
];

const ok = () => new Response(null, { status: 204 });
const problem = (status: number, code: string) => Response.json({ code }, { status, headers: { "content-type": "application/problem+json" } });

const mount = () =>
  render(
    <StepUpProvider>
      <EditAssignments staff={staff} roles={roles} />
    </StepUpProvider>,
  );

const open = () => fireEvent.click(screen.getByRole("button", { name: "Sửa" }));
const sheet = () => screen.getByRole("dialog", { name: "Sửa phân công" });
const save = () => fireEvent.click(within(sheet()).getByRole("button", { name: "Lưu phân công" }));
const values = (label: string) => screen.getAllByLabelText(new RegExp(`^${label}`)).map((el) => (el as HTMLInputElement | HTMLSelectElement).value);

const sent = async () => {
  const req = fetchMock.mock.calls[0]![0] as Request;
  return { method: req.method, path: new URL(req.url).pathname, body: await req.clone().json() };
};
const keyOf = (call: number) => (fetchMock.mock.calls[call]![0] as Request).headers.get("Idempotency-Key");
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

test("mở sheet với phân công hiện tại: vai trò, mã farm và mã kho", () => {
  mount();
  open();
  expect(sheet().textContent).toContain("Đỗ Ánh");
  expect(values("Vai trò")).toEqual(["warehouse", "production"]);
  expect(values("Mã farm")).toEqual(["", "farm-01"]);
  expect(values("Mã kho")).toEqual(["kho-hn, kho-hcm", ""]);
});

test("lưu thành công rồi lưu lại đúng nội dung đó với cùng version thì khóa khác", async () => {
  fetchMock.mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok());
  mount();
  open();
  save();
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
  expect(keyOf(0)).toMatch(UUID);
  open();
  save();
  expect(keyOf(1)).toMatch(UUID);
  expect(keyOf(1)).not.toBe(keyOf(0));
});

test("mất mạng rồi bấm lại không sửa gì thì cùng khóa; sửa một ô thì khóa khác", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed")).mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok());
  mount();
  open();
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledTimes(1));
  expect(keyOf(0)).toMatch(UUID);
  save();
  expect(keyOf(1)).toBe(keyOf(0));
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
  open();
  fireEvent.change(screen.getAllByLabelText(/^Mã farm/)[1]!, { target: { value: "farm-02" } });
  save();
  expect(keyOf(2)).toMatch(UUID);
  expect(keyOf(2)).not.toBe(keyOf(0));
});

test("401 step_up_required xác thực xong thì lần gửi thứ hai cùng khóa", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(new Response(null, { status: 204 })).mockResolvedValueOnce(ok());
  mount();
  open();
  save();
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.change(screen.getByLabelText(/Mã xác thực/), { target: { value: "123456" } });
  fireEvent.click(screen.getByRole("button", { name: "Xác thực và tiếp tục" }));
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
  expect(keyOf(0)).toMatch(UUID);
  expect(keyOf(2)).toBe(keyOf(0));
});

test("lưu gửi version và toàn bộ phân công; thành công thì báo, đóng sheet và tải lại dữ liệu", async () => {
  fetchMock.mockResolvedValueOnce(ok());
  mount();
  open();
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã lưu phân công", description: "Quyền mới có hiệu lực trong 5 phút." }));
  expect(await sent()).toEqual({
    method: "PUT",
    path: "/api/staff/nv-anh/assignments",
    body: {
      version: 7,
      assignments: [
        { roleCode: "warehouse", farms: [], warehouses: ["kho-hn", "kho-hcm"] },
        { roleCode: "production", farms: ["farm-01"], warehouses: [] },
      ],
    },
  });
  expect(router.refresh).toHaveBeenCalledTimes(1);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Sửa phân công" })).toBeNull());
});

test("dữ liệu sai thì không gửi, hiện lỗi ở phân công đó", () => {
  mount();
  open();
  fireEvent.change(screen.getAllByLabelText(/^Mã farm/)[1]!, { target: { value: "Farm 01" } });
  save();
  expect(within(sheet()).getByRole("alert").textContent).toBe("Mã chỉ gồm chữ thường, số và dấu gạch nối.");
  expect(fetchMock).not.toHaveBeenCalled();
  expect(router.refresh).not.toHaveBeenCalled();
});

test("last_owner: báo trong sheet, không toast, không tải lại, sheet vẫn mở", async () => {
  fetchMock.mockResolvedValueOnce(problem(409, "last_owner"));
  mount();
  open();
  save();
  const alert = await within(sheet()).findByRole("alert");
  expect(alert.textContent).toBe("Không gỡ được vai trò Chủ shopCần ít nhất một chủ shop đang hoạt động, phạm vi toàn hệ thống.");
  expect(toast).not.toHaveBeenCalled();
  expect(router.refresh).not.toHaveBeenCalled();
  expect(sheet()).toBeTruthy();
});

test("conflict: báo có người vừa sửa; Tải lại đóng sheet và tải lại dữ liệu", async () => {
  fetchMock.mockResolvedValueOnce(problem(409, "conflict"));
  mount();
  open();
  save();
  const alert = await within(sheet()).findByRole("alert");
  expect(alert.textContent).toContain("Có người vừa sửa phân công này");
  expect(toast).not.toHaveBeenCalled();
  expect(router.refresh).not.toHaveBeenCalled();
  fireEvent.click(within(alert).getByRole("button", { name: "Tải lại" }));
  expect(router.refresh).toHaveBeenCalledTimes(1);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Sửa phân công" })).toBeNull());
  expect(toast).not.toHaveBeenCalled();
});

test("lỗi khác (privilege_exceeded): toast lỗi, sheet vẫn mở, không tải lại", async () => {
  fetchMock.mockResolvedValueOnce(problem(403, "privilege_exceeded"));
  mount();
  open();
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Thao tác này vượt quá quyền của bạn. Hãy nhờ người có quyền cao hơn thực hiện." }));
  expect(sheet()).toBeTruthy();
  expect(router.refresh).not.toHaveBeenCalled();
});

test("mất mạng: toast chung, không tải lại", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed"));
  mount();
  open();
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." }));
  expect(router.refresh).not.toHaveBeenCalled();
});

test("đóng hộp thoại xác thực lại: không gửi lại, không toast, không tải lại, giữ nguyên dữ liệu", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required"));
  mount();
  open();
  fireEvent.change(screen.getAllByLabelText(/^Mã farm/)[1]!, { target: { value: "farm-02" } });
  save();
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.click(screen.getByRole("button", { name: "Đóng" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Xác thực lại" })).toBeNull());
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(toast).not.toHaveBeenCalled();
  expect(router.refresh).not.toHaveBeenCalled();
  expect(values("Mã farm")).toEqual(["", "farm-02"]);
});

test("bấm lưu lần hai khi lần đầu đang chờ: không gửi thêm lệnh", async () => {
  // Lần gửi đầu được giữ ở trạng thái chờ bằng promise tự điều khiển; không dùng hẹn giờ.
  let finish!: (response: Response) => void;
  fetchMock.mockReturnValueOnce(new Promise<Response>((resolve) => (finish = resolve)));
  mount();
  open();
  // Hai lần bấm gộp trong một act: nút chưa kịp khóa thì lần hai đã tới handler.
  act(() => {
    save();
    save();
  });
  expect(fetchMock).toHaveBeenCalledTimes(1);
  finish(ok());
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
});

test("502 thân rỗng: toast lỗi, không báo đã lưu, sheet vẫn mở, không tải lại", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 502, headers: { "Content-Length": "0" } }));
  mount();
  open();
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." }));
  expect(toast).toHaveBeenCalledTimes(1);
  expect(sheet()).toBeTruthy();
  expect(router.refresh).not.toHaveBeenCalled();
});
