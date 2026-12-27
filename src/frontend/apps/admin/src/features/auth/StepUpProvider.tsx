"use client";
import { problemCode } from "@minibox/api-clients";
import { Dialog, DialogContent } from "@minibox/ui";
import { createContext, type ReactNode, useCallback, useContext, useRef, useState } from "react";
import { CodeForm } from "./CodeForm";
import { api } from "@/shared/api/client";
import { errorText } from "@/shared/model/errorText";
import { messages } from "@/shared/model/messages";

/** Hàm chạy một lệnh gọi API, xác thực lại và gửi lại một lần khi API đòi step-up. */
type StepUp = <R extends { response: Response; error?: unknown }>(send: () => Promise<R>) => Promise<R | undefined>;

const StepUpContext = createContext<StepUp | null>(null);

/**
 * Giữ hộp thoại xác thực lại dùng chung cho mọi thao tác nhạy cảm bên trong.
 * Các thao tác cùng chờ xác thực dùng chung một hộp thoại.
 *
 * @param props - `children` là phần giao diện được dùng {@link useStepUp}.
 * @returns Phần con kèm hộp thoại xác thực lại.
 */
export const StepUpProvider = ({ children }: { children: ReactNode }) => {
  const [open, setOpen] = useState(false);
  const pending = useRef<{ promise: Promise<boolean>; resolve: (passed: boolean) => void } | null>(null);
  /** Số lần xác thực đạt, để biết một lệnh có được gửi trước lần xác thực gần nhất hay không. */
  const passes = useRef(0);

  const ask = () => {
    if (!pending.current) {
      let resolve!: (passed: boolean) => void;
      const promise = new Promise<boolean>((r) => (resolve = r));
      pending.current = { promise, resolve };
      setOpen(true);
    }
    return pending.current.promise;
  };

  const finish = (passed: boolean) => {
    pending.current?.resolve(passed);
    pending.current = null;
    setOpen(false);
  };

  const run = useCallback<StepUp>(async (send) => {
    const passesBefore = passes.current;
    const result = await send();
    if (problemCode(result.error) !== "step_up_required") return result;
    if (passes.current === passesBefore && !(await ask())) return undefined;
    return send();
  }, []);

  return (
    <StepUpContext.Provider value={run}>
      {children}
      <Dialog open={open} onOpenChange={(next) => !next && finish(false)}>
        <DialogContent title={messages.auth.stepUpTitle} description={messages.auth.stepUpDescription}>
          <CodeForm
            submitLabel={messages.auth.stepUpSubmit}
            onDone={() => finish(true)}
            send={async (code) => {
              const { error, response } = await api().POST("/api/auth/mfa/verify", { body: { code } });
              if (!response.ok) return errorText(error, response);
              passes.current += 1;
              return undefined;
            }}
          />
        </DialogContent>
      </Dialog>
    </StepUpContext.Provider>
  );
};

/**
 * Bọc một lệnh gọi API cần xác thực gần đây.
 *
 * @returns Hàm nhận `send`: trả kết quả của `send`; khi API trả `step_up_required` thì mở hộp thoại, xác thực xong gọi `send` thêm đúng một lần và trả kết quả đó; người dùng đóng hộp thoại thì trả `undefined`.
 * @throws Error khi dùng ngoài {@link StepUpProvider}.
 */
export const useStepUp = (): StepUp => {
  const run = useContext(StepUpContext);
  if (!run) throw new Error("useStepUp phải dùng trong StepUpProvider");
  return run;
};
