const EVENT_FILE_RE = /^[a-z][a-z0-9_]*\.[A-Z][A-Za-z0-9]*\.v[0-9]+\.schema\.json$/;
const META_KEYS = new Set(["title", "description"]);

/** isObject cho biết v có phải object thuần không. */
function isObject(v) {
  return v !== null && typeof v === "object" && !Array.isArray(v);
}

/** propPath tạo đường dẫn tới trường `field` của schema tại `path`. */
function propPath(path, field) {
  return `${path}.properties.${field}`;
}

/** compareGeneric so sánh hai giá trị ngoài các khóa đặc biệt, bỏ title/description ở mọi cấp. */
function compareGeneric(name, base, head, path, problems) {
  if (isObject(base) && isObject(head)) {
    compareSchema(name, base, head, path, problems);
    return;
  }
  if (Array.isArray(base) && Array.isArray(head)) {
    const n = Math.max(base.length, head.length);
    for (let i = 0; i < n; i++) compareGeneric(name, base[i], head[i], `${path}[${i}]`, problems);
    return;
  }
  if (JSON.stringify(base) !== JSON.stringify(head)) problems.push(`${name}: ${path}: thay đổi`);
}

/**
 * compareSchema so sánh một nút schema ở `base` với `head`.
 * Chỉ `title`/`description` được đổi tự do và chỉ được thêm trường không bắt buộc;
 * mọi khác biệt còn lại đều là thay đổi phá vỡ.
 */
function compareSchema(name, base, head, path, problems) {
  if (!isObject(base) || !isObject(head)) {
    if (JSON.stringify(base) !== JSON.stringify(head)) problems.push(`${name}: ${path}: thay đổi`);
    return;
  }
  // Khóa khác: bỏ qua title/description, xét đều mọi khóa còn lại.
  const keys = new Set([...Object.keys(base), ...Object.keys(head)].filter((k) => !META_KEYS.has(k)));
  for (const k of keys) {
    if (k === "properties" || k === "required" || k === "additionalProperties") continue;
    if (!(k in head)) problems.push(`${name}: ${path}.${k}: đã xóa`);
    else if (!(k in base)) problems.push(`${name}: ${path}.${k}: đã thêm`);
    else compareGeneric(name, base[k], head[k], `${path}.${k}`, problems);
  }

  // properties: xóa trường là phá vỡ; thêm trường chỉ được khi không bắt buộc (xét ở required).
  const baseProps = isObject(base.properties) ? base.properties : {};
  const headProps = isObject(head.properties) ? head.properties : {};
  for (const f of Object.keys(baseProps)) {
    if (!(f in headProps)) problems.push(`${name}: ${propPath(path, f)}: xóa trường`);
    else compareSchema(name, baseProps[f], headProps[f], propPath(path, f), problems);
  }

  // required: thêm hoặc bớt đều phá vỡ.
  const baseReq = new Set(Array.isArray(base.required) ? base.required : []);
  const headReq = new Set(Array.isArray(head.required) ? head.required : []);
  for (const f of headReq) if (!baseReq.has(f)) problems.push(`${name}: ${propPath(path, f)}: thêm required`);
  for (const f of baseReq) if (!headReq.has(f)) problems.push(`${name}: ${propPath(path, f)}: bớt required`);

  // additionalProperties: vắng mặt tương đương true.
  const baseAdd = "additionalProperties" in base ? base.additionalProperties : true;
  const headAdd = "additionalProperties" in head ? head.additionalProperties : true;
  if (isObject(baseAdd) && isObject(headAdd)) compareSchema(name, baseAdd, headAdd, `${path}.additionalProperties`, problems);
  else if (JSON.stringify(baseAdd) !== JSON.stringify(headAdd)) problems.push(`${name}: ${path}.additionalProperties: đổi additionalProperties`);
}

/**
 * eventSchemaProblems cho biết các thay đổi phá vỡ giữa `base` và `head` của schema `name`.
 * Trả rỗng khi chưa có bản cũ hoặc mọi thay đổi đều được phép.
 * @param {string} name
 * @param {object | null} base
 * @param {object | null} head
 * @returns {string[]}
 */
export function eventSchemaProblems(name, base, head) {
  if (!EVENT_FILE_RE.test(name)) return [`${name}: tên tệp không khớp <svc>.<Event>.v<n>.schema.json`];
  if (base === null || base === undefined) return [];
  if (head === null || head === undefined) return [`${name}: $: đã xóa tệp`];
  const problems = [];
  compareSchema(name, base, head, "$", problems);
  return problems;
}
