import { Fragment, type ReactNode } from "react";
import { cn } from "@/lib/cn";

/**
 * Intentionally tiny markdown renderer — enough to make assistant replies
 * readable (headings, lists, code, emphasis, links, blockquotes, rules)
 * without pulling in a heavy parser. Unknown syntax degrades to plain text.
 */
export function Markdown({ content, className }: { content: string; className?: string }) {
  return (
    <div
      className={cn(
        "space-y-2 text-[13px] leading-relaxed text-[var(--color-fg)] [overflow-wrap:anywhere]",
        className,
      )}
    >
      {renderBlocks(content)}
    </div>
  );
}

function renderBlocks(src: string): ReactNode[] {
  const lines = src.replace(/\r\n/g, "\n").split("\n");
  const out: ReactNode[] = [];
  let i = 0;
  let key = 0;

  while (i < lines.length) {
    const line = lines[i];

    // Fenced code block
    const fence = line.match(/^```(.*)$/);
    if (fence) {
      const body: string[] = [];
      i++;
      while (i < lines.length && !/^```/.test(lines[i])) {
        body.push(lines[i]);
        i++;
      }
      i++; // skip closing fence
      out.push(
        <pre
          key={key++}
          className="overflow-x-auto rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/60 p-3 font-mono text-[12px] leading-relaxed text-[var(--color-fg)]"
        >
          <code>{body.join("\n")}</code>
        </pre>,
      );
      continue;
    }

    // Blank line
    if (line.trim() === "") {
      i++;
      continue;
    }

    // Horizontal rule
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(line.trim())) {
      out.push(<hr key={key++} className="border-[var(--color-hairline)]" />);
      i++;
      continue;
    }

    // Heading
    const heading = line.match(/^(#{1,6})\s+(.*)$/);
    if (heading) {
      const level = heading[1].length;
      const size = level <= 1 ? "text-[16px]" : level === 2 ? "text-[15px]" : "text-[14px]";
      out.push(
        <div
          key={key++}
          className={cn("font-semibold text-[var(--color-fg-strong)]", size)}
        >
          {renderInline(heading[2])}
        </div>,
      );
      i++;
      continue;
    }

    // Blockquote
    if (/^>\s?/.test(line)) {
      const body: string[] = [];
      while (i < lines.length && /^>\s?/.test(lines[i])) {
        body.push(lines[i].replace(/^>\s?/, ""));
        i++;
      }
      out.push(
        <blockquote
          key={key++}
          className="border-l-2 border-[var(--color-border)] pl-3 text-[var(--color-muted)]"
        >
          {renderInline(body.join(" "))}
        </blockquote>,
      );
      continue;
    }

    // Unordered list
    if (/^\s*[-*+]\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*+]\s+/, ""));
        i++;
      }
      out.push(
        <ul key={key++} className="ml-4 list-disc space-y-1 marker:text-[var(--color-faint)]">
          {items.map((it, idx) => (
            <li key={idx}>{renderInline(it)}</li>
          ))}
        </ul>,
      );
      continue;
    }

    // Ordered list
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+\.\s+/, ""));
        i++;
      }
      out.push(
        <ol key={key++} className="ml-4 list-decimal space-y-1 marker:text-[var(--color-faint)]">
          {items.map((it, idx) => (
            <li key={idx}>{renderInline(it)}</li>
          ))}
        </ol>,
      );
      continue;
    }

    // Paragraph (collect consecutive non-blank, non-structural lines)
    const para: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== "" &&
      !/^```/.test(lines[i]) &&
      !/^(#{1,6})\s+/.test(lines[i]) &&
      !/^>\s?/.test(lines[i]) &&
      !/^\s*[-*+]\s+/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i])
    ) {
      para.push(lines[i]);
      i++;
    }
    out.push(
      <p key={key++} className="whitespace-pre-wrap">
        {renderInline(para.join("\n"))}
      </p>,
    );
  }

  return out;
}

// Inline: `code`, **bold**, *italic*/_italic_, [text](url) and bare
// addresses. Processed in a single left-to-right pass so the earliest match
// always wins.
const INLINE_RE =
  /(`[^`]+`)|(\*\*[^*]+\*\*)|(\*[^*]+\*)|(_[^_]+_)|(\[[^\]]+\]\([^)]+\))|(https?:\/\/[^\s<>()]*[^\s<>().,;:!?'"])/;

/**
 * A short label for an address of GitHub, as GitHub writes it: a pull
 * request or an issue is "repo#12", a commit "repo@1a2b3c4".
 */
export function githubLabel(url: string): string | null {
  const m = url.match(/^https?:\/\/github\.com\/[^/]+\/([^/]+)\/(pull|issues|commit)\/([0-9a-f]+)(?:[/?#].*)?$/i);
  if (!m) return null;
  if (m[2] === "commit") return `${m[1]}@${m[3].slice(0, 7)}`;
  return /^\d+$/.test(m[3]) ? `${m[1]}#${m[3]}` : null;
}

function renderInline(text: string): ReactNode {
  const nodes: ReactNode[] = [];
  let rest = text;
  let key = 0;

  while (rest.length > 0) {
    const m = INLINE_RE.exec(rest);
    if (!m || m.index === undefined) {
      nodes.push(<Fragment key={key++}>{rest}</Fragment>);
      break;
    }
    if (m.index > 0) {
      nodes.push(<Fragment key={key++}>{rest.slice(0, m.index)}</Fragment>);
    }
    const token = m[0];
    if (token.startsWith("`")) {
      nodes.push(
        <code
          key={key++}
          className="rounded-[4px] border border-[var(--color-border)] bg-[var(--color-bg)]/60 px-1 py-px font-mono text-[12px] text-[var(--color-fg-strong)]"
        >
          {token.slice(1, -1)}
        </code>,
      );
    } else if (token.startsWith("**")) {
      nodes.push(
        <strong key={key++} className="font-semibold text-[var(--color-fg-strong)]">
          {token.slice(2, -2)}
        </strong>,
      );
    } else if (token.startsWith("*") || token.startsWith("_")) {
      nodes.push(
        <em key={key++} className="italic">
          {token.slice(1, -1)}
        </em>,
      );
    } else {
      const link = token.match(/^\[([^\]]+)\]\(([^)]+)\)$/) ?? (token.startsWith("http") ? [token, token, token] : null);
      if (link) {
        const short = link[1] === link[2] ? githubLabel(link[2]) : null;
        nodes.push(
          <a
            key={key++}
            href={link[2]}
            target="_blank"
            rel="noreferrer"
            title={short ? link[2] : undefined}
            className={cn(
              "text-[var(--color-accent)] underline-offset-2 hover:underline",
              short && "font-medium",
            )}
          >
            {short ?? link[1]}
          </a>,
        );
      } else {
        nodes.push(<Fragment key={key++}>{token}</Fragment>);
      }
    }
    rest = rest.slice(m.index + token.length);
  }

  return nodes;
}
