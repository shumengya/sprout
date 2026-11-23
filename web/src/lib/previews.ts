// 刚发出的图片在事件里没有落盘路径（记录器写完文件后才回填，转发给页面的那份不带），
// 这里按提问正文记下发送时的本地预览，对话区据此显示缩略图。刷新页面后历史事件带着 path，从 /api/files 取。

const previews = new Map<string, string[]>();
const order: string[] = [];
const limit = 50;

export function rememberPreviews(text: string, urls: string[]) {
  if (urls.length === 0) return;
  previews.set(text, urls);
  order.push(text);
  while (order.length > limit) previews.delete(order.shift()!);
}

export function previewsFor(text: string): string[] {
  return previews.get(text) ?? [];
}
