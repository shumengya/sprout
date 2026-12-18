// 刚发出的图片在事件里没有落盘路径（记录器写完文件后才回填，转发给页面的那份不带），
// 这里按提问正文记下发送时的本地预览，对话区据此显示缩略图。刷新页面后历史事件带着 path，从 /api/files 取。

const previews = new Map<string, string[]>();
let chars = 0;

export function rememberPreviews(text: string, urls: string[]) {
  if (urls.length === 0) return;
  for (const url of previews.get(text) ?? []) chars -= url.length;
  previews.delete(text);
  previews.set(text, urls);
  for (const url of urls) chars += url.length;
  // 预览是 data URL，限制总大小，避免连续发送大图后整页一直占用这些内存。
  while (chars > (32 << 20) || previews.size > 50) {
    const [key, oldest] = previews.entries().next().value!;
    for (const url of oldest) chars -= url.length;
    previews.delete(key);
  }
}

export function previewsFor(text: string): string[] {
  return previews.get(text) ?? [];
}
