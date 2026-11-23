import { describe, expect, it } from "vitest";
import { renderMarkdown } from "./markdown";

describe("renderMarkdown", () => {
  it("渲染常见 Markdown", () => {
    const html = renderMarkdown("# 标题\n\n- 一\n- 二\n\n`code` **粗**\n\n```go\nfunc main() {}\n```");
    expect(html).toContain("<h1>标题</h1>");
    expect(html).toContain("<li>一</li>");
    expect(html).toContain("<strong>粗</strong>");
    expect(html).toContain('class="hljs language-go"');
  });

  it("原始 HTML 被转义，不会执行", () => {
    const html = renderMarkdown('<script>alert(1)</script><img src=x onerror="alert(1)">');
    expect(html).not.toContain("<script");
    expect(html).not.toContain("<img");
    expect(html).toContain("&lt;script&gt;");
  });

  it("javascript: 链接被去掉，链接在新窗口打开", () => {
    const html = renderMarkdown("[点我](javascript:alert(1)) [正常](https://example.com)");
    expect(html).not.toContain("javascript:");
    expect(html).toContain('href="https://example.com"');
    expect(html).toContain('target="_blank"');
    expect(html).toContain('rel="noopener noreferrer"');
  });

  it("外部图片不加载，改成链接；会话图片照常显示", () => {
    const html = renderMarkdown("![密钥](https://evil.test/?q=secret) ![截图](/api/files/s.images/a.png)");
    expect(html).not.toContain('src="https://evil.test');
    expect(html).toContain("[图片：密钥]");
    expect(html).toContain('<img src="/api/files/s.images/a.png"');
  });

  it("代码块里的 HTML 原样显示", () => {
    const html = renderMarkdown("```\n<b>不是粗体</b>\n```");
    expect(html).toContain("&lt;b&gt;");
  });
});
