/**
 * Lấy dữ liệu của một lời gọi BFF.
 *
 * @param result - Kết quả lời gọi: `data` khi thành công, và `response`.
 * @returns `data`.
 * @throws Error kèm mã trạng thái khi không có `data`.
 */
export const dataOf = <T>({ data, response }: { data?: T; response: Response }): T => {
  if (!data) throw new Error(`bff-admin trả ${response.status}`);
  return data;
};
