/** Các nhóm test, theo thứ tự chạy. */
export const GROUPS = ["scripts", "contracts", "go", "rabbitmq", "frontend", "e2e"];

const rules = [
  [/^(?:.*\.md|docs\/.*)$/, []],
  [/^contracts\//, ["contracts", "go", "rabbitmq", "frontend", "e2e"]],
  [/^src\/backend\//, ["go", "rabbitmq", "e2e"]],
  [/^database\//, ["go", "rabbitmq", "e2e"]],
  [/^scripts\/e2e\.mjs$/, ["scripts", "e2e"]],
  [/^scripts\/dev\.mjs$/, ["scripts", "e2e"]],
  [/^scripts\/images\.mjs$/, ["scripts", "e2e"]],
  [/^scripts\/(?:test\.mjs|lib\/goLint\.mjs|lib\/goTestOutput\.mjs|lib\/goCoverage\.mjs)$/, ["scripts", "go", "rabbitmq", "e2e"]],
  [/^scripts\/lib\/(?:rabbitmqTests|testContainers)\.mjs$/, ["scripts", "rabbitmq", "e2e"]],
  [/^scripts\/lib\//, ["scripts", "e2e"]],
  [/^scripts\//, ["scripts"]],
  [/^deploy\//, ["e2e"]],
  [/^src\/frontend\/e2e\//, ["frontend", "e2e"]],
  [/^src\/frontend\/package\.json$/, ["scripts", "frontend", "e2e"]],
  [/^src\/frontend\//, ["frontend", "e2e"]],
];

/**
 * groupsFor trả các nhóm test bị ảnh hưởng bởi danh sách file đổi.
 * Mọi thay đổi code đều chọn thêm `e2e`; markdown và `docs/` chọn không nhóm nào.
 * File lạ (không khớp luật nào) kéo theo mọi nhóm.
 * @param {string[]} files
 * @returns {string[]}
 */
export function groupsFor(files) {
  const hit = new Set();
  for (const raw of files) {
    const f = raw.replaceAll("\\", "/");
    const rule = rules.find(([re]) => re.test(f));
    for (const g of rule ? rule[1] : GROUPS) hit.add(g);
  }
  return GROUPS.filter((g) => hit.has(g));
}
