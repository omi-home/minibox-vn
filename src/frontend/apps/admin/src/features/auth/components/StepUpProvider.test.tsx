import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { StepUpProvider, useStepUp } from "./StepUpProvider";

type Result = { response: Response; error?: unknown; data?: string };

const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => vi.stubGlobal("fetch", fetchMock));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
});

const ok = (data: string): Result => ({ response: new Response(null, { status: 200 }), data });
const fail = (status: number, code: string): Result => ({ response: new Response(null, { status }), error: { code } });
const stepUp = () => fail(401, "step_up_required");
const verified = () => new Response(null, { status: 204 });

const mount = () => {
  let run!: ReturnType<typeof useStepUp>;
  const Probe = () => {
    run = useStepUp();
    return null;
  };
  render(
    <StepUpProvider>
      <Probe />
    </StepUpProvider>,
  );
  return (send: () => Promise<Result>) => {
    let promise!: Promise<Result | undefined>;
    act(() => {
      promise = run(send);
    });
    return promise;
  };
};

const sender = (...results: Result[]) => {
  const send = vi.fn<() => Promise<Result>>();
  for (const r of results) send.mockResolvedValueOnce(r);
  return send;
};

const submitCode = (code = "123456") => {
  fireEvent.change(screen.getByLabelText(/Mã xác thực/), { target: { value: code } });
  fireEvent.click(screen.getByRole("button", { name: "Xác thực và tiếp tục" }));
};

const closeDialog = () => fireEvent.click(screen.getByRole("button", { name: "Đóng" }));

test("response thường: trả nguyên, không mở hộp thoại", async () => {
  const run = mount();
  const result = ok("Ánh");
  const send = sender(result);
  expect(await run(send)).toBe(result);
  expect(send).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("lỗi khác step_up_required: trả nguyên, không mở hộp thoại", async () => {
  const run = mount();
  const result = fail(403, "forbidden");
  const send = sender(result);
  expect(await run(send)).toBe(result);
  expect(send).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("step_up_required: mở hộp thoại, mã đúng thì send chạy lại đúng một lần", async () => {
  fetchMock.mockResolvedValueOnce(verified());
  const run = mount();
  const second = ok("Đức");
  const send = sender(stepUp(), second);
  const promise = run(send);

  await screen.findByRole("dialog", { name: "Xác thực lại" });
  expect(screen.getByText("Thao tác này cần xác thực trong 5 phút gần nhất. Xong, hệ thống làm tiếp việc bạn đang dở.")).toBeTruthy();
  expect(document.activeElement).toBe(screen.getByLabelText(/Mã xác thực/));
  expect(send).toHaveBeenCalledTimes(1);
  submitCode();

  expect(await promise).toBe(second);
  expect(send).toHaveBeenCalledTimes(2);
  const request = fetchMock.mock.calls[0]![0] as Request;
  expect([request.method, new URL(request.url).pathname, await request.json()]).toEqual(["POST", "/api/auth/mfa/verify", { code: "123456" }]);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

test("lần gửi lại vẫn step_up_required: trả kết quả đó, không mở lại hộp thoại", async () => {
  fetchMock.mockResolvedValueOnce(verified());
  const run = mount();
  const second = stepUp();
  const send = sender(stepUp(), second);
  const promise = run(send);
  await screen.findByRole("dialog");
  submitCode();
  expect(await promise).toBe(second);
  expect(send).toHaveBeenCalledTimes(2);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

test("mã sai: hộp thoại còn mở, hiện lỗi, send chưa chạy lại", async () => {
  fetchMock.mockResolvedValueOnce(Response.json({ code: "mfa_code_invalid" }, { status: 400 }));
  const run = mount();
  const send = sender(stepUp());
  void run(send);
  await screen.findByRole("dialog");
  submitCode("000000");
  expect(await screen.findByText("Mã không đúng hoặc đã dùng. Hãy nhập mã khác.")).toBeTruthy();
  expect(screen.getByRole("dialog")).toBeTruthy();
  expect(send).toHaveBeenCalledTimes(1);
});

test("mã sai không tính là đã xác thực: step_up_required về muộn vẫn chờ hộp thoại", async () => {
  fetchMock.mockResolvedValueOnce(Response.json({ code: "mfa_code_invalid" }, { status: 400 }));
  const run = mount();
  let answerLate!: (r: Result) => void;
  const slow = vi.fn<() => Promise<Result>>().mockImplementationOnce(() => new Promise((resolve) => (answerLate = resolve)));
  const slowPromise = run(slow);
  void run(sender(stepUp()));
  await screen.findByRole("dialog");
  submitCode("000000");
  await screen.findByText("Mã không đúng hoặc đã dùng. Hãy nhập mã khác.");

  await act(async () => answerLate(stepUp()));
  expect(slow).toHaveBeenCalledTimes(1);
  closeDialog();
  expect(await slowPromise).toBeUndefined();
});

test("đóng hộp thoại: undefined, send không chạy lại; thao tác sau mở hộp thoại mới", async () => {
  const run = mount();
  const send = sender(stepUp());
  const promise = run(send);
  await screen.findByRole("dialog");
  closeDialog();
  expect(await promise).toBeUndefined();
  expect(send).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("dialog")).toBeNull();

  void run(sender(stepUp()));
  expect(await screen.findByRole("dialog")).toBeTruthy();
  expect(fetchMock).not.toHaveBeenCalled();
});

test("hai thao tác cùng cần xác thực: một hộp thoại, cả hai chạy tiếp", async () => {
  fetchMock.mockResolvedValueOnce(verified());
  const run = mount();
  const lan = ok("Lan");
  const duc = ok("Đức");
  const first = sender(stepUp(), lan);
  const second = sender(stepUp(), duc);
  const results = Promise.all([run(first), run(second)]);
  await screen.findByRole("dialog");
  expect(screen.getAllByRole("dialog")).toHaveLength(1);
  submitCode();
  expect(await results).toEqual([lan, duc]);
  expect(first).toHaveBeenCalledTimes(2);
  expect(second).toHaveBeenCalledTimes(2);
  expect(fetchMock).toHaveBeenCalledTimes(1);
});

test("hai thao tác đang chờ, đóng hộp thoại: cả hai undefined và không chạy lại", async () => {
  const run = mount();
  const first = sender(stepUp());
  const second = sender(stepUp());
  const results = Promise.all([run(first), run(second)]);
  await screen.findByRole("dialog");
  closeDialog();
  expect(await results).toEqual([undefined, undefined]);
  expect(first).toHaveBeenCalledTimes(1);
  expect(second).toHaveBeenCalledTimes(1);
});

test("step_up_required về muộn sau khi đã xác thực: chạy lại ngay, không hỏi mã lần nữa", async () => {
  fetchMock.mockResolvedValueOnce(verified());
  const run = mount();
  const late = ok("muộn");
  let answerLate!: (r: Result) => void;
  const slow = vi
    .fn<() => Promise<Result>>()
    .mockImplementationOnce(() => new Promise((resolve) => (answerLate = resolve)))
    .mockResolvedValueOnce(late);
  const slowPromise = run(slow);
  const fast = run(sender(stepUp(), ok("sớm")));
  await screen.findByRole("dialog");
  submitCode();
  await fast;

  await act(async () => answerLate(stepUp()));
  expect(await slowPromise).toBe(late);
  expect(slow).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("useStepUp ngoài StepUpProvider: báo lỗi", () => {
  const Probe = () => {
    useStepUp();
    return null;
  };
  vi.spyOn(console, "error").mockImplementation(() => {});
  expect(() => render(<Probe />)).toThrow("useStepUp phải dùng trong StepUpProvider");
  vi.restoreAllMocks();
});
