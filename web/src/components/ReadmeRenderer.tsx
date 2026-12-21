import { Children, isValidElement, useMemo, useState } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import rehypeRaw from "rehype-raw";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import { ChevronRight } from "lucide-react";
import { resolveMarkdownAssetUrl, stripYamlFrontmatter } from "@/lib/markdown";
import { cn } from "@/lib/utils";

interface ReadmeRendererProps {
  content: string;
  baseResolveUrl?: string;
  showModeToggle?: boolean;
  className?: string;
}

const proseClass = cn(
  "min-w-0 max-w-full overflow-hidden text-sm leading-relaxed text-zinc-300 break-words [overflow-wrap:anywhere]",
  // Inline-block images keep badge/shield strips on a single line while standalone images stay block inside <p>.
  "[&_a]:text-zinc-100 [&_a]:underline [&_a]:decoration-white/30 [&_a]:underline-offset-4 [&_a:hover]:decoration-white",
  "[&_img]:inline-block [&_img]:max-w-full [&_img]:h-auto [&_img]:align-middle [&_img]:rounded-lg",
  "[&_h1]:mt-6 [&_h1]:mb-3 [&_h1]:border-b [&_h1]:border-white/[0.08] [&_h1]:pb-2 [&_h1]:text-xl [&_h1]:font-semibold [&_h1]:tracking-tight [&_h1]:text-zinc-50 [&_h1:first-child]:mt-0",
  "[&_h2]:mt-6 [&_h2]:mb-2.5 [&_h2]:border-b [&_h2]:border-white/[0.07] [&_h2]:pb-1.5 [&_h2]:text-base [&_h2]:font-semibold [&_h2]:tracking-tight [&_h2]:text-zinc-100 [&_h2:first-child]:mt-0",
  "[&_h3]:mt-5 [&_h3]:mb-2 [&_h3]:text-sm [&_h3]:font-semibold [&_h3]:text-zinc-100",
  "[&_h4]:mt-4 [&_h4]:mb-1.5 [&_h4]:text-sm [&_h4]:font-medium [&_h4]:text-zinc-200",
  "[&_p]:my-2.5 [&_p:first-child]:mt-0 [&_p:last-child]:mb-0",
  "[&_ul]:my-2.5 [&_ul]:list-disc [&_ul]:space-y-1 [&_ul]:pl-5",
  "[&_ol]:my-2.5 [&_ol]:list-decimal [&_ol]:space-y-1 [&_ol]:pl-5",
  "[&_li>p]:my-1",
  "[&_blockquote]:my-3 [&_blockquote]:border-l-2 [&_blockquote]:border-white/20 [&_blockquote]:pl-4 [&_blockquote]:text-zinc-400",
  "[&_hr]:my-5 [&_hr]:border-white/[0.08]",
  "[&_code]:rounded [&_code]:border [&_code]:border-white/[0.07] [&_code]:bg-white/[0.05] [&_code]:px-1.5 [&_code]:py-0.5 [&_code]:font-mono [&_code]:text-[12px] [&_code]:text-zinc-200",
  "[&_pre]:my-3 [&_pre]:max-w-full [&_pre]:overflow-x-auto [&_pre]:overscroll-x-contain [&_pre]:rounded-xl [&_pre]:border [&_pre]:border-white/[0.08] [&_pre]:bg-[#0c0c0f] [&_pre]:p-4",
  "[&_pre_code]:rounded-none [&_pre_code]:border-0 [&_pre_code]:bg-transparent [&_pre_code]:p-0 [&_pre_code]:text-[12.5px] [&_pre_code]:leading-relaxed [&_pre_code]:whitespace-pre [&_pre_code]:text-zinc-200",
);

// Hugging Face READMEs frequently mix GFM with raw HTML (<img>, <details>/<summary>,
// <picture>, centered <div>/<p> header blocks, tables). rehype-raw parses HTML while
// rehype-sanitize strips scripts and event handlers for XSS defense-in-depth.
const sanitizeSchema = {
  ...defaultSchema,
  tagNames: [
    ...(defaultSchema.tagNames ?? []),
    "details",
    "summary",
    "picture",
    "source",
    "center",
  ],
  attributes: {
    ...defaultSchema.attributes,
    "*": [...(defaultSchema.attributes?.["*"] ?? []), "align"],
    img: [...(defaultSchema.attributes?.img ?? []), "loading", "width", "height", "align"],
    source: ["srcset", "src", "type", "media", "sizes"],
    details: ["open"],
  },
};

export function ReadmeRenderer({
  content,
  baseResolveUrl,
  showModeToggle = true,
  className,
}: ReadmeRendererProps) {
  const [mode, setMode] = useState<"rendered" | "raw">("rendered");

  const body = useMemo(() => stripYamlFrontmatter(content), [content]);

  const components = useMemo<Components>(
    () => ({
      a: ({ node: _node, href, children, ...props }) => {
        const resolved = resolveMarkdownAssetUrl(href, baseResolveUrl);
        const isAnchor = Boolean(resolved?.startsWith("#"));
        return (
          <a
            {...props}
            href={resolved}
            target={isAnchor ? undefined : "_blank"}
            rel={isAnchor ? undefined : "noopener noreferrer"}
          >
            {children}
          </a>
        );
      },
      img: ({ node: _node, src, alt, ...props }) => (
        <img
          {...props}
          src={resolveMarkdownAssetUrl(src, baseResolveUrl)}
          alt={alt ?? ""}
          loading="lazy"
          className="inline-block max-w-full rounded-lg align-middle"
        />
      ),
      details: ({ children }) => {
        const items = Children.toArray(children);
        const idx = items.findIndex((c) => isValidElement(c));
        const summary = idx >= 0 ? items[idx] : null;
        const rest = idx >= 0 ? items.slice(idx + 1) : items;
        return (
          <details className="group my-3 overflow-hidden rounded-lg border border-white/10 bg-white/[0.025] [&[open]>summary]:border-b [&[open]>summary]:border-white/10">
            {summary}
            <div className="space-y-2 p-3.5 [&>:first-child]:mt-0 [&>:last-child]:mb-0">
              {rest}
            </div>
          </details>
        );
      },
      summary: ({ children }) => (
        <summary className="flex cursor-pointer list-none items-center gap-2 px-3.5 py-2.5 text-sm font-medium text-zinc-100 select-none hover:bg-white/[0.03] marker:content-none [&::-webkit-details-marker]:hidden">
          <ChevronRight
            className="size-4 shrink-0 text-zinc-400 transition-transform duration-150 group-[[open]]:rotate-90"
            strokeWidth={1.75}
          />
          <span>{children}</span>
        </summary>
      ),
      table: ({ children }) => (
        <div className="my-3 w-full max-w-full overflow-x-auto overscroll-x-contain rounded-lg border border-white/10">
          <table className="w-full border-collapse text-xs">{children}</table>
        </div>
      ),
      th: ({ children }) => (
        <th className="border-b border-r border-white/[0.08] bg-white/[0.04] px-3 py-2 text-left font-medium whitespace-nowrap text-zinc-200 last:border-r-0">
          {children}
        </th>
      ),
      td: ({ children }) => (
        <td className="border-b border-r border-white/[0.06] px-3 py-2 text-left whitespace-nowrap text-zinc-300 last:border-r-0">
          {children}
        </td>
      ),
      strong: ({ children }) => <strong className="font-semibold text-zinc-100">{children}</strong>,
    }),
    [baseResolveUrl],
  );

  return (
    <div className={cn("min-w-0 max-w-full space-y-3", className)}>
      {showModeToggle && (
        <div className="flex items-center justify-end">
          <div className="inline-flex rounded-lg border border-white/10 bg-white/[0.03] p-0.5 text-xs">
            <button
              type="button"
              onClick={() => setMode("rendered")}
              className={cn(
                "cursor-pointer rounded-md px-2.5 py-1 font-medium transition-colors",
                mode === "rendered"
                  ? "bg-white/10 text-zinc-100"
                  : "text-zinc-400 hover:text-zinc-200",
              )}
            >
              Rendered
            </button>
            <button
              type="button"
              onClick={() => setMode("raw")}
              className={cn(
                "cursor-pointer rounded-md px-2.5 py-1 font-medium transition-colors",
                mode === "raw"
                  ? "bg-white/10 text-zinc-100"
                  : "text-zinc-400 hover:text-zinc-200",
              )}
            >
              Raw
            </button>
          </div>
        </div>
      )}

      {mode === "raw" ? (
        <pre className="max-h-[600px] w-full max-w-full overflow-auto rounded-xl border border-white/[0.08] bg-[#0c0c0f] p-5 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-zinc-300">
          {content}
        </pre>
      ) : (
        <div className={cn("min-w-0 max-w-full rounded-xl border border-white/[0.08] bg-[#0b0b0e]/70 p-6", proseClass)}>
          <ReactMarkdown
            remarkPlugins={[remarkGfm]}
            rehypePlugins={[rehypeRaw, [rehypeSanitize, sanitizeSchema]]}
            components={components}
          >
            {body}
          </ReactMarkdown>
        </div>
      )}
    </div>
  );
}
