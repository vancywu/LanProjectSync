import { describe, expect, it } from "vitest";
import { renderAssistantMarkdown } from "./assistantMarkdown";

const tick = "`";

describe("renderAssistantMarkdown", () => {
  it("escapes raw html and script payloads", () => {
    const html = renderAssistantMarkdown('<img src=x onerror="alert(1)">');
    expect(html).not.toContain("<img");
    expect(html).toContain("&lt;img");
    expect(html).not.toContain("onerror=\"");
  });

  it("renders bold and inline code", () => {
    expect(renderAssistantMarkdown("**重点** 和 " + tick + "code" + tick)).toBe("<p><strong>重点</strong> 和 <code>code</code></p>");
  });

  it("renders a fenced code block without formatting inside", () => {
    const fence = tick.repeat(3);
    const html = renderAssistantMarkdown(fence + "ts\nconst x = 1 < 2;\n" + fence);
    expect(html).toBe("<pre><code>const x = 1 &lt; 2;</code></pre>");
  });

  it("only links http(s) urls", () => {
    const html = renderAssistantMarkdown("[文档](https://example.com/a?b=1) [坏链接](javascript:alert(1))");
    expect(html).toContain('<a href="https://example.com/a?b=1" target="_blank" rel="noopener noreferrer">文档</a>');
    expect(html).not.toContain('href="javascript');
  });

  it("preserves line breaks", () => {
    expect(renderAssistantMarkdown("第一行\n第二行")).toBe("<p>第一行<br>第二行</p>");
  });
});
