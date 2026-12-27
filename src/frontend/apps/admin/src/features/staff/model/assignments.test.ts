import { expect, test } from "vitest";
import { type Draft, draftErrors, fromDrafts, toDrafts } from "./assignments";

const draft = (role: string, scope: Partial<Draft> = {}): Draft => ({ role, limited: false, farms: "", warehouses: "", ...scope });
const limited = (role: string, warehouses: string, farms = "") => draft(role, { limited: true, warehouses, farms });
const codes = (prefix: string, n: number) => Array.from({ length: n }, (_, i) => `${prefix}-${i}`).join(", ");

const format = "Mã chỉ gồm chữ thường, số và dấu gạch nối.";
const tooMany = "Mỗi nhân viên có tối đa 50 trang trại và kho.";

test("tách mã theo dấu phẩy và khoảng trắng, bỏ mã lặp, giữ thứ tự", () => {
  expect(fromDrafts([limited("warehouse", "kho-hn, kho-hcm kho-hn", " farm-02,,farm-01\nfarm-02 ")])).toEqual([
    { roleCode: "warehouse", farms: ["farm-02", "farm-01"], warehouses: ["kho-hn", "kho-hcm"] },
  ]);
});

test("không giới hạn hoặc là Chủ shop thì gửi phạm vi rỗng", () => {
  expect(fromDrafts([draft("qc", { farms: "farm-01", warehouses: "kho-hn" }), limited("owner", "kho-hn", "farm-01")])).toEqual([
    { roleCode: "qc", farms: [], warehouses: [] },
    { roleCode: "owner", farms: [], warehouses: [] },
  ]);
});

test("toDrafts: có mã farm hoặc kho là giới hạn, không có là toàn hệ thống", () => {
  expect(
    toDrafts([
      { roleCode: "warehouse", farms: [], warehouses: ["kho-hn", "kho-hcm"] },
      { roleCode: "production", farms: ["farm-01"], warehouses: [] },
      { roleCode: "qc", farms: [], warehouses: [] },
    ]),
  ).toEqual([
    { role: "warehouse", limited: true, farms: "", warehouses: "kho-hn, kho-hcm" },
    { role: "production", limited: true, farms: "farm-01", warehouses: "" },
    { role: "qc", limited: false, farms: "", warehouses: "" },
  ]);
});

test("chưa chọn vai trò, trùng vai trò, giới hạn mà không có mã", () => {
  expect(draftErrors([draft(""), draft("qc"), draft("qc"), limited("warehouse", " , "), draft("")])).toEqual([
    "Hãy chọn một vai trò.",
    "",
    "Vai trò này đã có ở trên. Gộp phạm vi vào một phân công.",
    "Nhập ít nhất một mã farm hoặc kho.",
    "Hãy chọn một vai trò.",
  ]);
});

test.each(["Kho-HN", "kho_hn", "-kho", "kho-đà-nẵng", "a".repeat(41)])("mã sai dạng %s ở kho hoặc farm", (code) => {
  expect(draftErrors([limited("warehouse", `kho-hn, ${code}`), limited("production", "", code)])).toEqual([format, format]);
});

test("mã đúng dạng dài 1 và 40 ký tự; Chủ shop và phân công toàn hệ thống không xét mã", () => {
  expect(draftErrors([limited("warehouse", `1, ${"a".repeat(40)}`), limited("owner", "SAI"), draft("qc", { warehouses: "SAI" })])).toEqual(["", "", ""]);
});

test("đúng 50 farm và kho khác nhau thì được, mã lặp giữa các vai trò tính một lần", () => {
  expect(draftErrors([limited("warehouse", codes("kho", 30)), limited("qc", codes("kho", 30)), limited("production", "", codes("farm", 20))])).toEqual(["", "", ""]);
});

test("quá 50 tính trên mọi vai trò; cùng mã ở farm và kho là hai phạm vi; báo ở phân công làm vượt", () => {
  expect(draftErrors([limited("warehouse", codes("m", 30)), limited("production", "", codes("m", 21)), limited("qc", "m-0")])).toEqual(["", tooMany, ""]);
});

test("phạm vi không gửi đi thì không tính vào giới hạn", () => {
  expect(draftErrors([draft("qc", { warehouses: codes("kho", 51) }), limited("owner", codes("kho", 51)), limited("warehouse", "kho-hn")])).toEqual(["", "", ""]);
});
