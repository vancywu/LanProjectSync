function escapeHTML(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function inline(value: string): string {
  let text = escapeHTML(value);
  const code: string[] = [];
  text = text.replace(/`([^`\n]+)`/g, (_all, body: string) => {
    const token = "\u0000CODE" + code.length + "\u0000";
    code.push("<code>" + body + "</code>");
    return token;
  });
  text = text.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (_all, label: string, url: string) => {
    return '<a href="' + url + '" target="_blank" rel="noopener noreferrer">' + label + "</a>";
  });
  text = text.replace(/\*\*([^*\n]+)\*\*/g, "<strong>$1</strong>");
  text = text.replace(/\u0000CODE(\d+)\u0000/g, (_all, index: string) => code[Number(index)] || "");
  return text;
}

/** Render the small Markdown subset used by assistant messages. Everything is
 * escaped before tags are inserted, so model output cannot inject HTML. */
export function renderAssistantMarkdown(source: string): string {
  const lines = String(source || "").replace(/\r\n?/g, "\n").split("\n");
  const out: string[] = [];
  let text: string[] = [];
  let code: string[] = [];
  let inCode = false;
  const flushText = () => {
    if (!text.length) return;
    out.push("<p>" + text.map((line) => inline(line)).join("<br>") + "</p>");
    text = [];
  };
  const flushCode = () => {
    out.push("<pre><code>" + escapeHTML(code.join("\n")) + "</code></pre>");
    code = [];
  };
  for (const line of lines) {
    if (line.trimStart().startsWith("```")) {
      if (inCode) {
        flushCode();
        inCode = false;
      } else {
        flushText();
        inCode = true;
      }
      continue;
    }
    if (inCode) {
      code.push(line);
    } else {
      text.push(line);
    }
  }
  if (inCode) flushCode();
  flushText();
  return out.join("");
}
