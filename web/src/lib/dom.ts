// 动态文本只走 append 的文本节点路径，不作为 HTML 解析。
export function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", ...children: (Node | string)[]) {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  node.append(...children);
  return node;
}

export function button(cls: string, click: () => void, ...children: (Node | string)[]) {
  const node = el("button", cls, ...children);
  node.type = "button";
  node.onclick = click;
  return node;
}

export function iconButton(label: string, icon: Node, click: () => void, cls = "") {
  const node = button(cls, click, icon);
  node.ariaLabel = node.title = label;
  return node;
}
