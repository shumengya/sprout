// 只解析源码中固定的 SVG，外部数据不能传入图形模板。
const shapes = {
  Drive: `<path d="M3 14l3-10h12l3 10"/><rect x="2" y="13" width="20" height="7" rx="2"/><path d="M6 16.5h.01m3 0h.01"/>`,
  Home: `<path d="M3 10l9-7 9 7v10H3zM9 20v-7h6v7"/>`,
  Archive: `<path d="M3 4h18v4H3zM5 8v12h14V8M10 12h4"/>`,
  Clock: `<circle cx="12" cy="12" r="9"/><path d="M12 6v6l4 2"/>`,
  Copy: `<rect x="8" y="8" width="12" height="13" rx="2" /><path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v10a1 1 0 0 0 1 1h1" />`,
  Plus: `<path d="M12 5v14M5 12h14" />`,
  Close: `<path d="M6 6l12 12M18 6L6 18" />`,
  Chevron: `<path d="M9 6l6 6-6 6" />`,
  Sun: `<circle cx="12" cy="12" r="4" />
      <path d="M12 2v2M12 20v2M2 12h2M20 12h2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" />`,
  Moon: `<path d="M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z" />`,
  Pencil: `<path d="M4 20h4L19 9l-4-4L4 16v4z" />
      <path d="M13.5 6.5l4 4" />`,
  Trash: `<path d="M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13M10 11v6M14 11v6" />`,
  Image: `<rect x="3" y="4" width="18" height="16" rx="3" />
      <circle cx="9" cy="10" r="1.6" />
      <path d="M4 17l5-4.5 4 3.5 3-2.5 4 3.5" />`,
  Panel: `<rect x="3" y="4" width="18" height="16" rx="3" /><path d="M9 4v16" />`,
  Folder: `<path d="M2.5 7V6a2 2 0 0 1 2-2H9l2.5 3h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-15a2 2 0 0 1-2-2zM3 9h18" />`,
  Search: `<circle cx="10.5" cy="10.5" r="6.8" /><path d="m16 16 5 5" />`,
  Settings: `<path d="m10 2-.6 2.4-2 .9L5.2 4 2.8 8l1.8 1.8v4.4L2.8 16l2.4 4 2.2-1.3 2 .9L10 22h4l.6-2.4 2-.9 2.2 1.3 2.4-4-1.8-1.8V9.8L21.2 8l-2.4-4-2.2 1.3-2-.9L14 2z" /><circle cx="12" cy="12" r="3.5" />`,
  Chat: `<path d="M6 4h12a3 3 0 0 1 3 3v8a3 3 0 0 1-3 3H9l-5 3v-4a3 3 0 0 1-1-2V7a3 3 0 0 1 3-3Z" /><path d="M8 9h8M8 13h5" />`,
  Branch: `<circle cx="6" cy="5" r="2" /><circle cx="18" cy="6" r="2" /><circle cx="6" cy="19" r="2" /><path d="M6 7v10m0-1c0-6 12 0 12-8" />`,
  Arrow: `<path d="M12 20V4m-7 7 7-7 7 7" />`,
  Model: `<path d="m12 2 9 5v10l-9 5-9-5V7zM3 7l9 5 9-5m-9 5v10M7.5 4.5l9 5" />`,
  Lightbulb: `<path d="M9 17c0-3-4-4-4-8a7 7 0 1 1 14 0c0 4-4 5-4 8zM10 21h4" />`,
  Code: `<path d="m7 7-5 5 5 5m10-10 5 5-5 5M14 4l-4 16" />`,
  Warning: `<path d="M10.3 4a2 2 0 0 1 3.4 0l8.1 14a2 2 0 0 1-1.7 3H3.9a2 2 0 0 1-1.7-3zM12 9v5m0 3v.2"/>`,
  Info: `<circle cx="12" cy="12" r="9" /><path d="M12 11v5m0-9v.5" />`,
  Check: `<path d="m5 12 4.5 4.5L19 7" />`,
  Plug: `<path d="m14 4 2-2m4 8 2-2m-10 4 4 4 3-3a5 5 0 0 0-7-7l-3 3 3 3Zm-4-2-4 4a4 4 0 0 0 6 6l4-4M2 22l3-3m2-10 8 8" />`,
  Book: `<path d="M12 6C9 4 6 4 2 5v14c4-1 7-1 10 1 3-2 6-2 10-1V5c-4-1-7-1-10 1v14" />`,
  Hook: `<path d="M15 7v9a5 5 0 0 1-10 0v-4l3 3" /><circle cx="15" cy="4.5" r="2.5" />`,
  File: `<path d="M13 3H5v18h14V9l-6-6Zm0 0v6h6M8 13h8m-8 4h6" />`,
  Refresh: `<path d="M20 11a8 8 0 0 0-14-5L3 9m0-5v5h5m-4 4a8 8 0 0 0 14 5l3-3m0 5v-5h-5" />`,
};

export function icon(name: keyof typeof shapes, size = 16) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("width", String(size));
  svg.setAttribute("height", String(size));
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.8");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.ariaHidden = "true";
  svg.innerHTML = shapes[name];
  return svg;
}

export function logo(size: number) {
  const img = new Image(size, size);
  img.src = size <= 24 ? "/favicon.svg" : "/sprout.svg";
  img.alt = "";
  return img;
}

export function seedling() {
  const template = document.createElement("template");
  template.innerHTML = `<svg width="152" height="116" viewBox="0 0 152 116" fill="none" aria-hidden="true">
      <ellipse cx="76" cy="110" rx="33" ry="3.5" fill="currentColor" opacity=".1" />
      <image href="/sprout.svg" x="24" width="104" height="104" />
      <path d="M15 34Q16 44 24 45Q16 46 15 56Q14 46 6 45Q14 44 15 34ZM135 59Q136 66 142 67Q136 68 135 75Q134 68 128 67Q134 66 135 59Z" fill="#F4B740" />
      <circle cx="125" cy="28" r="3" fill="#65CDA0" />
    </svg>`;
  return template.content;
}
