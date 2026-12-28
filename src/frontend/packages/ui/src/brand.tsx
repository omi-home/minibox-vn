/*
 * Nhận diện Minibox (spec §5, #663): logo là khối hộp isometric chữ M (cùng hình hộp in ở màn đăng nhập); biểu tượng tải là khối isometric 30° vẽ bằng currentColor
 * (ba mặt độ đậm khác nhau) nên theo màu chữ của nơi đặt (nút, trang).
 */
import { type ComponentProps } from "react";
import { cx } from "./cx";

/** Ba mặt (trên, trái, phải) của khối isometric trên lưới 32×32, tâm (16, 17). */
const faces = {
  top: "16,4 28,11 16,18 4,11",
  left: "4,11 16,18 16,30 4,23",
  right: "28,11 16,18 16,30 28,23",
};

/**
 * Hình khối hộp chữ M của Minibox, nguồn duy nhất cho logo ({@link Logo}, {@link flyToCart}), favicon ({@link cubeFaviconSvg}) và
 * hộp in ở màn đăng nhập shop (print-box.tsx). Khối isometric cạnh 10, góc 30°, đỉnh trước của mặt trên ở gốc toạ độ; mỗi mục là
 * danh sách điểm SVG (`points`), riêng `layers` là đường `d`.
 */
export const cubeGeometry = {
  /** Khung nhìn bao trọn khối đậy nắp. */
  viewBox: "-9.2 -11.6 18.4 22.2",
  /** Mặt bên trái (sáng) và phải (tối) của thân. */
  left: "-8.66,-5 0,0 0,10 -8.66,5",
  right: "0,0 8.66,-5 8.66,5 0,10",
  /** Vân lớp in ngang hai mặt bên. */
  layers: "M-8.66 -2L0 3L8.66 -2M-8.66 0.5L0 5.5L8.66 0.5M-8.66 3L0 8L8.66 3",
  /** Chữ M trên mặt phải. */
  mark: "1.73,7.6 1.73,0.6 4.33,2.5 6.93,-2.4 6.93,4.6",
  /** Miệng hộp (đáy tối) và mặt trong hai vách sau, lộ ra khi nắp mở. */
  hollow: "0,-10 8.66,-5 0,0 -8.66,-5",
  wallLeft: "-8.66,-5 0,-10 0,-6 -8.66,-1",
  wallRight: "0,-10 8.66,-5 8.66,-1 0,-6",
  /** Nắp dày 1.1: mép trái, mép phải, mặt trên, băng keo. */
  lidLeft: "-8.66,-6.1 0,-1.1 0,0 -8.66,-5",
  lidRight: "0,-1.1 8.66,-6.1 8.66,-5 0,0",
  lidTop: "0,-11.1 8.66,-6.1 0,-1.1 -8.66,-6.1",
  tape: "-4.33,-8.6 4.33,-3.6 4.33,-2.5",
} as const;

/**
 * Khối logo theo nhóm: thân, lòng hộp (hiện khi nắp mở), hoa giấy (tung ra khi nắp mở), nắp (bật mở định kỳ). Màu và chuyển động
 * đặt ở theme.css `.logo-cube`. Dùng cho cả JSX và chuỗi SVG.
 */
const cubeParts: [part: string, shapes: [tag: "polygon" | "polyline" | "path" | "rect", face: string, attributes: Record<string, string>][]][] = [
  [
    "body",
    [
      ["polygon", "left", { points: cubeGeometry.left }],
      ["polygon", "right", { points: cubeGeometry.right }],
      ["path", "layers", { d: cubeGeometry.layers }],
      ["polyline", "mark", { points: cubeGeometry.mark }],
    ],
  ],
  [
    "inside",
    [
      ["polygon", "hollow", { points: cubeGeometry.hollow }],
      ["polygon", "wall-left", { points: cubeGeometry.wallLeft }],
      ["polygon", "wall-right", { points: cubeGeometry.wallRight }],
      ["polygon", "rim", { points: cubeGeometry.hollow }],
    ],
  ],
  // Hoa giấy nằm sẵn trong miệng hộp (sau nắp), CSS bắn mỗi mảnh theo hướng riêng (:nth-child).
  ["confetti", Array.from({ length: 8 }, (_, i) => ["rect", `confetti-${i}`, { x: "-0.6", y: "-6.4", width: "1.2", height: "0.7", rx: "0.15" }])],
  [
    "lid",
    [
      ["polygon", "lid-left", { points: cubeGeometry.lidLeft }],
      ["polygon", "lid-right", { points: cubeGeometry.lidRight }],
      ["polygon", "lid-top", { points: cubeGeometry.lidTop }],
      ["polyline", "tape", { points: cubeGeometry.tape }],
    ],
  ],
];
const cubeViewBox = cubeGeometry.viewBox;

/**
 * Favicon Minibox (`app/icon.svg` của shop và admin): khối đậy nắp vẽ từ {@link cubeGeometry}, màu token chính đổi theo sáng/tối.
 * File icon.svg là bản sinh ra; brand.test.tsx so khớp và `vitest -u` ghi lại khi đổi hình.
 */
export const cubeFaviconSvg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${cubeGeometry.viewBox}">
  <!-- Sinh từ cubeGeometry trong packages/ui/src/brand.tsx; đổi hình ở đó rồi chạy vitest -u, không sửa tay. -->
  <style>
    .left { fill: oklch(0.38 0.08 165); }
    .right { fill: oklch(0.3 0.065 165); }
    .lid { fill: oklch(0.46 0.075 165); }
    .ink { fill: none; stroke: oklch(0.97 0.015 160); stroke-width: 1.6; stroke-linecap: round; stroke-linejoin: round; }
    .tape { fill: none; stroke: oklch(0.78 0.14 75); stroke-width: 1.4; }
    @media (prefers-color-scheme: dark) {
      .left { fill: oklch(0.72 0.1 160); }
      .right { fill: oklch(0.6 0.09 160); }
      .lid { fill: oklch(0.8 0.08 160); }
      .ink { stroke: oklch(0.18 0.04 165); }
    }
  </style>
  <polygon class="left" points="${cubeGeometry.left}"/>
  <polygon class="right" points="${cubeGeometry.right}"/>
  <polyline class="ink" points="${cubeGeometry.mark}"/>
  <polygon class="right" points="${cubeGeometry.lidRight}"/>
  <polygon class="left" points="${cubeGeometry.lidLeft}"/>
  <polygon class="lid" points="${cubeGeometry.lidTop}"/>
  <polyline class="tape" points="${cubeGeometry.tape}"/>
</svg>
`;

/** Khối hộp chữ M dạng chuỗi SVG cho phần tử dựng ngoài React ({@link flyToCart}). */
const cubeMarkup = `<svg viewBox="${cubeViewBox}">${cubeParts
  .map(
    ([part, shapes]) =>
      `<g data-part="${part}">${shapes
        .map(([tag, face, attributes]) => `<${tag} data-face="${face}" ${Object.entries(attributes).map(([name, value]) => `${name}="${value}"`).join(" ")}/>`)
        .join("")}</g>`,
  )
  .join("")}</svg>`;

/** Thuộc tính của {@link Logo}. */
export type LogoProps = {
  /** Kèm chữ "inibox.vn" nối sau khối chữ M (bản đầy đủ đọc "Minibox.vn"); mặc định có. Tắt để còn bản rút gọn: chỉ khối M. */
  withWordmark?: boolean;
  /** Tên đọc cho trình đọc màn hình; mặc định "Minibox" (đổi khi logo là link, vd. "Về trang chủ Minibox"). */
  title?: string;
  /** Class cho khung ngoài (cỡ chữ quyết định cỡ logo: khối cao 1.7em). Đổi màu khối bằng biến `--cube-face`, `--cube-ink`. */
  className?: string;
  /** `inverse` khi đặt trên mảng thương hiệu xanh rừng (`bg-brand`): chữ sáng, khối đảo màu, ".vn" hổ phách. */
  tone?: "default" | "inverse";
};

/**
 * Logo Minibox: khối hộp isometric chữ M trên mặt phải, vân lớp in, nắp dán băng keo, cùng hình hộp in ở màn đăng nhập shop.
 * Khi tải, khối được in dựng từ dưới lên theo từng lớp rồi đậy nắp; sau đó cứ vài giây nắp bật mở, hoa giấy tung ra rồi nắp đậy lại
 * (theme.css `.logo-cube`). Bản đầy đủ nối chữ "inibox.vn" ngay sau khối để đọc thành "Minibox.vn". Giảm chuyển động: hiện ngay khối
 * đã đậy nắp, không in, không tung hoa.
 *
 * @param props - {@link LogoProps}.
 * @returns Khung logo có vai trò ảnh và tên đọc; khối và chữ bên trong ẩn với trình đọc màn hình.
 */
export const Logo = ({ withWordmark = true, title = "Minibox", className, tone = "default" }: LogoProps) => {
  const inverse = tone === "inverse";
  return (
    <span
      role="img"
      aria-label={title}
      className={cx(
        "inline-flex items-center gap-[0.03em]",
        inverse ? "text-brand-foreground [&_.logo-cube]:[--cube-face:var(--color-brand-foreground)] [&_.logo-cube]:[--cube-ink:var(--color-brand)]" : "text-foreground",
        className,
      )}
    >
      <span aria-hidden className="logo-cube">
        <svg viewBox={cubeViewBox}>
          {cubeParts.map(([part, shapes]) => (
            <g key={part} data-part={part}>
              {shapes.map(([Tag, face, attributes]) => (
                <Tag key={face} data-face={face} {...attributes} />
              ))}
            </g>
          ))}
        </svg>
      </span>
      {withWordmark && (
        <span aria-hidden className="logo-word font-display text-[1.125em] font-bold leading-none tracking-tight">
          <span className="logo-word-ink">
            inibox<span className={cx("text-[0.72em]", inverse ? "text-highlight" : "text-primary")}>.vn</span>
          </span>
          {/* Đầu phun máy in 3D: nâng theo lớp đang in (logo-nozzle), chạy qua lại mỗi lớp (span con). */}
          <span className="logo-nozzle">
            <span />
          </span>
        </span>
      )}
    </span>
  );
};

/**
 * Hiệu ứng thêm vào giỏ: một hộp Minibox (khối chữ M) bật lên từ `source`, bay theo đường vòng vào phần tử `[data-cart-target]`
 * (nút giỏ trên header, {@link ShopShell} đã gắn sẵn), rồi giỏ nảy nhẹ. Chỉ để trang trí: không chặn thao tác, bỏ qua khi người dùng
 * bật giảm chuyển động hoặc trang không có giỏ. Gọi sau khi thêm giỏ thành công; cập nhật số trong giỏ khi promise xong.
 *
 * @param source - Phần tử hộp bay ra (nút "Thêm vào giỏ" hoặc ảnh sản phẩm).
 * @returns Promise xong khi hộp đã vào giỏ, hoặc ngay lập tức nếu bỏ qua hiệu ứng.
 */
export const flyToCart = async (source: Element) => {
  const target = document.querySelector("[data-cart-target]");
  const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  if (!target || reduced || typeof source.animate !== "function") return;

  const size = 32;
  const from = source.getBoundingClientRect();
  const to = target.getBoundingClientRect();
  const x0 = from.left + from.width / 2 - size / 2;
  const y0 = from.top + from.height / 2 - size / 2;
  const dx = to.left + to.width / 2 - size / 2 - x0;
  const dy = to.top + to.height / 2 - size / 2 - y0;
  // Đỉnh vòng bay cao hơn điểm cao nhất 110px nhưng không vượt mép trên màn hình (giỏ thường nằm sát đỉnh trên header).
  const peak = Math.max(Math.min(y0, y0 + dy) - 110, 12) - y0;

  // Lớp ngoài chạy ngang đều, lớp giữa lên rồi rơi: hai chuyển động ghép thành đường parabol.
  const outer = document.createElement("span");
  outer.className = "cart-fly";
  outer.setAttribute("aria-hidden", "true");
  Object.assign(outer.style, { left: `${x0}px`, top: `${y0}px`, fontSize: `${size / 1.7}px` });
  outer.innerHTML = `<span><span class="logo-cube">${cubeMarkup}</span></span>`;
  document.body.append(outer);

  const duration = 800;
  outer.animate([{ transform: "translateX(0)" }, { transform: `translateX(${dx}px)` }], { duration, easing: "cubic-bezier(0.3, 0, 0.6, 1)" });
  const arc = (outer.firstElementChild as HTMLElement).animate(
    [
      { transform: "translateY(0) scale(0.5)", opacity: 0, easing: "cubic-bezier(0.2, 0.7, 0.4, 1)" },
      { transform: `translateY(${peak}px) scale(1.15)`, opacity: 1, offset: 0.42, easing: "cubic-bezier(0.6, 0, 0.8, 0.4)" },
      { transform: `translateY(${dy}px) scale(0.3)`, opacity: 0.85 },
    ],
    { duration },
  );
  await arc.finished.catch(() => undefined);
  outer.remove();
  target.animate([{ transform: "scale(1)" }, { transform: "scale(1.22) rotate(-6deg)" }, { transform: "scale(0.96)" }, { transform: "scale(1)" }], {
    duration: 420,
    easing: "cubic-bezier(0.32, 0.72, 0, 1)",
  });
};

const sizes = { sm: "size-4", md: "size-8", lg: "size-14" };

/** Thuộc tính của {@link CubeLoader}. */
export type CubeLoaderProps = {
  /** Cỡ: `sm` trong nút, `md` trong khối nội dung (mặc định), `lg` cả trang. */
  size?: keyof typeof sizes;
  /** Nhãn cho trình đọc màn hình; mặc định "Đang tải". Truyền `null` khi đặt trong phần tử đã báo bận (nút `aria-busy`). */
  label?: string | null;
  /** Class bổ sung (màu theo `text-*`). */
  className?: string;
};

/**
 * Khối lập phương quay từng nấc 120° (các mặt đổi chỗ như lật hộp), thay cho vòng quay tròn.
 * Đứng yên khi người dùng bật giảm chuyển động.
 *
 * @param props - {@link CubeLoaderProps}.
 * @returns Biểu tượng tải, có `role="status"` khi có nhãn.
 */
export const CubeLoader = ({ size = "md", label = "Đang tải", className }: CubeLoaderProps) => {
  const a11y: ComponentProps<"svg"> = label === null ? { "aria-hidden": true } : { role: "status", "aria-label": label };
  return (
    <svg viewBox="0 0 32 34" className={cx(sizes[size], "shrink-0", className)} {...a11y}>
      <g className="origin-[16px_17px] animate-cube-spin">
        <polygon points={faces.top} fill="currentColor" />
        <polygon points={faces.left} fill="currentColor" fillOpacity={0.45} />
        <polygon points={faces.right} fill="currentColor" fillOpacity={0.7} />
      </g>
    </svg>
  );
};
