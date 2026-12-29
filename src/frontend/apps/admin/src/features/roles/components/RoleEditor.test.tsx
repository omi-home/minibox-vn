import { toast } from "@minibox/ui";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { StepUpProvider } from "@/features/auth/components/StepUpProvider";
import { type RoleDetail, RoleEditor } from "./RoleEditor";

// Radix đo ô đánh dấu bằng ResizeObserver, jsdom không có.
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

const role: RoleDetail = {
  code: "warehouse",
  name: "Nhân viên kho",
  description: "Nhập, xuất, giữ hàng",
  limitation: "Trong phạm vi kho được giao.",
  permissions: ["identity.staff.read", "identity.audit.read"],
  holderCount: 2,
  version: 4,
  holders: [
    { id: "nv-anh", displayName: "Đỗ Ánh", farms: [], warehouses: ["kho-hn", "kho-hcm"] },
    { id: "nv-duc", displayName: "Lê Đức", farms: ["trai-01"], warehouses: [] },
  ],
};

const ok = () => new Response(null, { status: 204 });
const problem = (status: number, code: string) => Response.json({ code }, { status, headers: { "content-type": "application/problem+json" } });

const mount = (value: RoleDetail = role, canEdit = true) =>
  render(
    <StepUpProvider>
      <RoleEditor role={value} canEdit={canEdit} />
    </StepUpProvider>,
  );

const box = (label: string) => screen.getByRole("checkbox", { name: new RegExp(`^${label}`) });
const toggle = (label: string) => fireEvent.click(box(label));
const checked = () => screen.getAllByRole("checkbox").map((c) => c.getAttribute("aria-checked") === "true");
const initial = [true, false, false, false, false, true];
const bar = () => screen.queryByText("Chưa lưu:")?.parentElement?.textContent ?? null;
const button = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement;
const save = () => fireEvent.click(button("Lưu quyền"));

const sent = async (call = 0) => {
  const req = fetchMock.mock.calls[call]![0] as Request;
  return { method: req.method, path: new URL(req.url).pathname, body: await req.clone().json() };
};
const keyOf = (call: number) => (fetchMock.mock.calls[call]![0] as Request).headers.get("Idempotency-Key");
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

test("hiện tên, mô tả, quyền đang có và người đang giữ kèm phạm vi", () => {
  mount();
  expect(screen.getByRole("heading", { level: 1, name: "Nhân viên kho" })).toBeTruthy();
  expect(screen.getByText("Nhập, xuất, giữ hàng. Trong phạm vi kho được giao.")).toBeTruthy();
  expect(checked()).toEqual(initial);
  expect(screen.getAllByText("Xác thực lại")).toHaveLength(3);
  expect(screen.getByRole("heading", { name: "Đang giữ vai trò này (2)" })).toBeTruthy();
  expect(screen.getAllByRole("listitem").map((li) => li.textContent)).toEqual(["Đỗ Ánhkho-hn, kho-hcm", "Lê Đứctrai-01"]);
  expect(screen.getByRole("link", { name: "Đỗ Ánh" }).getAttribute("href")).toBe("/staff/nv-anh");
  expect(bar()).toBeNull();
  expect(screen.queryByText("Chủ shop luôn có mọi quyền")).toBeNull();
});

test("chưa ai giữ vai trò: báo chưa giao", () => {
  mount({ ...role, holderCount: 0, holders: [] });
  expect(screen.getByText("Chưa giao cho ai.")).toBeTruthy();
  expect(screen.queryByRole("list")).toBeNull();
});

test("đổi quyền: thanh Chưa lưu ghi số quyền thêm, bỏ và số người bị ảnh hưởng", () => {
  mount();
  toggle("Xem vai trò");
  expect(bar()).toBe("Chưa lưu: thêm 1 quyền. Ảnh hưởng 2 người.");
  toggle("Quản lý tài khoản");
  toggle("Xem nhật ký");
  expect(bar()).toBe("Chưa lưu: thêm 2 quyền, bỏ 1 quyền. Ảnh hưởng 2 người.");
  toggle("Xem vai trò");
  toggle("Quản lý tài khoản");
  expect(bar()).toBe("Chưa lưu: bỏ 1 quyền. Ảnh hưởng 2 người.");
  toggle("Xem nhật ký");
  expect(bar()).toBeNull();
});

test("Bỏ thay đổi trả về như cũ, không gửi gì", () => {
  mount();
  toggle("Xem vai trò");
  toggle("Xem nhân viên");
  fireEvent.click(button("Bỏ thay đổi"));
  expect(checked()).toEqual(initial);
  expect(bar()).toBeNull();
  expect(fetchMock).not.toHaveBeenCalled();
});

test("lưu: gửi version và toàn bộ quyền; đòi step-up thì xác thực rồi gửi lại, báo đã lưu và tải lại", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok());
  mount();
  toggle("Xem vai trò");
  toggle("Xem nhật ký");
  save();
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.change(screen.getByLabelText(/^Mã xác thực/), { target: { value: "123456" } });
  fireEvent.click(screen.getByRole("button", { name: "Xác thực và tiếp tục" }));
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã lưu quyền của Nhân viên kho", description: "Có hiệu lực trong 5 phút." }));
  const change = {
    method: "PUT",
    path: "/api/roles/warehouse/permissions",
    body: { version: 4, permissions: ["identity.staff.read", "identity.role.read"] },
  };
  expect(await sent(0)).toEqual(change);
  expect((await sent(1)).path).toBe("/api/auth/mfa/verify");
  expect(await sent(2)).toEqual(change);
  expect(router.refresh).toHaveBeenCalledTimes(1);
  // Dữ liệu mới chưa về: thanh lưu đã ẩn và ô giữ đúng tập vừa lưu, không gửi trùng version cũ.
  expect(bar()).toBeNull();
  expect(checked()).toEqual([true, false, false, true, false, false]);
});

test("mất mạng rồi lưu lại không đổi gì thì cùng khóa", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed")).mockResolvedValueOnce(ok());
  mount();
  toggle("Xem vai trò");
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledTimes(1));
  expect(keyOf(0)).toMatch(UUID);
  save();
  expect(keyOf(1)).toBe(keyOf(0));
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
});

test("mất mạng rồi đổi thêm một quyền rồi lưu lại thì khóa khác", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed")).mockResolvedValueOnce(ok());
  mount();
  toggle("Xem vai trò");
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledTimes(1));
  expect(keyOf(0)).toMatch(UUID);
  toggle("Xem nhân viên");
  save();
  expect(keyOf(1)).toMatch(UUID);
  expect(keyOf(1)).not.toBe(keyOf(0));
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
});

test("401 step_up_required xác thực xong thì lần gửi thứ hai cùng khóa", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(new Response(null, { status: 204 })).mockResolvedValueOnce(ok());
  mount();
  toggle("Xem vai trò");
  save();
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.change(screen.getByLabelText(/^Mã xác thực/), { target: { value: "123456" } });
  fireEvent.click(screen.getByRole("button", { name: "Xác thực và tiếp tục" }));
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
  expect(keyOf(0)).toMatch(UUID);
  expect(keyOf(2)).toBe(keyOf(0));
});

test("lưu thành công rồi đổi tập quyền lưu tiếp thì khóa khác", async () => {
  fetchMock.mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok());
  mount();
  toggle("Xem vai trò");
  save();
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
  expect(keyOf(0)).toMatch(UUID);
  toggle("Xem nhân viên");
  save();
  expect(keyOf(1)).toMatch(UUID);
  expect(keyOf(1)).not.toBe(keyOf(0));
});

test("409 idempotency_key_reused: toast câu ở Task 6, gửi lại dùng khóa mới", async () => {
  fetchMock.mockResolvedValueOnce(problem(409, "idempotency_key_reused")).mockResolvedValueOnce(ok());
  mount();
  toggle("Xem vai trò");
  save();
  await waitFor(() =>
    expect(toast).toHaveBeenCalledWith({
      tone: "danger",
      title: "Yêu cầu không khớp với lần gửi trước. Hãy thử lại.",
    }),
  );
  expect(router.refresh).not.toHaveBeenCalled();
  expect(bar()).toBe("Chưa lưu: thêm 1 quyền. Ảnh hưởng 2 người.");
  save();
  expect(keyOf(1)).toMatch(UUID);
  expect(keyOf(1)).not.toBe(keyOf(0));
});

test("đóng hộp thoại xác thực lại: không gửi lại, không toast, giữ thay đổi", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required"));
  mount();
  toggle("Xem vai trò");
  save();
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.click(screen.getByRole("button", { name: "Đóng" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Xác thực lại" })).toBeNull());
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(toast).not.toHaveBeenCalled();
  expect(router.refresh).not.toHaveBeenCalled();
  expect(bar()).toBe("Chưa lưu: thêm 1 quyền. Ảnh hưởng 2 người.");
});

test("409 conflict: báo có người vừa sửa, giữ thay đổi; Tải lại tải dữ liệu mới", async () => {
  fetchMock.mockResolvedValueOnce(problem(409, "conflict"));
  mount();
  toggle("Xem vai trò");
  save();
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toBe("Có người vừa sửa vai trò nàyHãy tải lại để xem quyền mới nhất rồi sửa lại.Tải lại");
  expect(toast).not.toHaveBeenCalled();
  expect(router.refresh).not.toHaveBeenCalled();
  expect(bar()).toBe("Chưa lưu: thêm 1 quyền. Ảnh hưởng 2 người.");
  fireEvent.click(button("Tải lại"));
  expect(router.refresh).toHaveBeenCalledTimes(1);
});

test.each([
  ["đổi một quyền", () => toggle("Xem nhân viên")],
  ["gửi lại", () => save()],
])("câu báo conflict mất khi %s", async (_, act) => {
  fetchMock.mockResolvedValueOnce(problem(409, "conflict")).mockReturnValueOnce(new Promise<Response>(() => {}));
  mount();
  toggle("Xem vai trò");
  save();
  await screen.findByRole("alert");
  act();
  expect(screen.queryByRole("alert")).toBeNull();
});

test("Bỏ thay đổi cũng bỏ câu báo conflict", async () => {
  fetchMock.mockResolvedValueOnce(problem(409, "conflict"));
  mount();
  toggle("Xem vai trò");
  save();
  await screen.findByRole("alert");
  fireEvent.click(button("Bỏ thay đổi"));
  toggle("Xem vai trò");
  expect(screen.queryByRole("alert")).toBeNull();
});

test("lỗi khác (privilege_exceeded): toast lỗi, giữ thay đổi, không tải lại", async () => {
  fetchMock.mockResolvedValueOnce(problem(403, "privilege_exceeded"));
  mount();
  toggle("Xem vai trò");
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Thao tác này vượt quá quyền của bạn. Hãy nhờ người có quyền cao hơn thực hiện." }));
  expect(screen.queryByRole("alert")).toBeNull();
  expect(router.refresh).not.toHaveBeenCalled();
  expect(bar()).toBe("Chưa lưu: thêm 1 quyền. Ảnh hưởng 2 người.");
});

test("mất mạng: toast chung, giữ thay đổi và gửi lại được", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed")).mockResolvedValueOnce(ok());
  mount();
  toggle("Xem vai trò");
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." }));
  expect(router.refresh).not.toHaveBeenCalled();
  expect(button("Lưu quyền").disabled).toBe(false);
  save();
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
});

test("đang gửi: khóa nút và ô, bấm lần hai không gửi thêm", async () => {
  // Lần gửi được giữ ở trạng thái chờ bằng promise tự điều khiển; không dùng hẹn giờ.
  let finish!: (response: Response) => void;
  fetchMock.mockReturnValueOnce(new Promise<Response>((resolve) => (finish = resolve)));
  mount();
  toggle("Xem vai trò");
  // Hai lần bấm gộp trong một act: nút chưa kịp khóa thì lần hai đã tới handler.
  act(() => {
    save();
    save();
  });
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(button("Lưu quyền").disabled).toBe(true);
  expect(button("Bỏ thay đổi").disabled).toBe(true);
  expect(screen.getAllByRole("checkbox").every((c) => (c as HTMLButtonElement).disabled)).toBe(true);
  finish(ok());
  await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
});

test.each([
  ["vai trò owner", { ...role, code: "owner" }, true],
  ["thiếu quyền sửa", role, false],
])("%s: ô khóa, không có thanh lưu", (_, value, canEdit) => {
  mount(value, canEdit);
  expect(screen.getAllByRole("checkbox").map((c) => (c as HTMLButtonElement).disabled)).toEqual(Array(6).fill(true));
  toggle("Xem vai trò");
  expect(checked()).toEqual(initial);
  expect(bar()).toBeNull();
  expect(screen.queryByRole("button", { name: "Lưu quyền" })).toBeNull();
  expect(screen.queryByText("Chủ shop luôn có mọi quyền") !== null).toBe(value.code === "owner");
});

test("502 thân rỗng: báo lỗi chung, không báo đã lưu, không tải lại, giữ thay đổi", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 502, headers: { "Content-Length": "0" } }));
  mount();
  toggle("Xem vai trò");
  save();
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." }));
  expect(toast).toHaveBeenCalledTimes(1);
  expect(router.refresh).not.toHaveBeenCalled();
  expect(bar()).toBe("Chưa lưu: thêm 1 quyền. Ảnh hưởng 2 người.");
});
