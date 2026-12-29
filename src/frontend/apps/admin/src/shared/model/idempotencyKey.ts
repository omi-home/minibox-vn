/** Mã lỗi cho thấy server đã xử lý khóa xong, nên khóa cũ phải bỏ để lần gửi sau dùng khóa mới. */
const SETTLED_CODES: readonly string[] = ["idempotency_result_withheld", "idempotency_key_reused"];

/** Kết quả một lần gửi để `settle` quyết định có giữ khóa hay không. */
export type IdempotencyOutcome = { ok: boolean; code?: string };

/**
 * Bộ khóa chống trùng cho một form: cùng nội dung gửi lại thì dùng lại một UUID cho đến khi có kết quả dứt khoát.
 *
 * @returns `keyFor` lấy khóa cho nội dung gửi; `settle` ghi nhận kết quả để quyết định giữ hay bỏ khóa.
 */
export function createIdempotencyKeys(): {
  keyFor(content: unknown): string;
  settle(outcome: IdempotencyOutcome): void;
} {
  let pending: { body: string; key: string } | undefined;
  return {
    keyFor(content: unknown): string {
      const body = JSON.stringify(content);
      if (pending?.body === body) return pending.key;
      pending = { body, key: crypto.randomUUID() };
      return pending.key;
    },
    settle(outcome: IdempotencyOutcome): void {
      if (outcome.ok || (outcome.code !== undefined && SETTLED_CODES.includes(outcome.code))) {
        pending = undefined;
      }
    },
  };
}
