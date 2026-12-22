/** Các nhóm test, theo thứ tự chạy. */
export const GROUPS = ["scripts", "contracts", "go", "frontend", "e2e"];

const rules = [
  [/^(?:.*\.md|docs\/.*)$/, []],
  [/^contracts\//, ["contracts", "go", "frontend"]],
  [/^src\/backend\//, ["go"]],
  [/^database\//, ["go"]],
  [/^scripts\//, ["scripts"]],
  [/^deploy\//, ["e2e"]],
  [/^src\/frontend\/e2e\//, ["e2e"]],
  [/^src\/frontend\/package\.json$/, ["scripts", "frontend"]],
  [/^src\/frontend\//, ["frontend"]],
];

/**
 * groupsFor trả các nhóm test bị ảnh hưởng bởi danh sách file đổi.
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
