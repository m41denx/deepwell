/**
 * Removes leading YAML frontmatter (`--- ... ---`) commonly present at the top
 * of Hugging Face model and dataset README.md cards.
 */
export function stripYamlFrontmatter(raw: string): string {
  const normalized = raw.replace(/^\uFEFF/, "");
  const match = normalized.match(/^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/);
  if (!match) return normalized;
  return normalized.slice(match[0].length).replace(/^\r?\n+/, "");
}

/**
 * Resolves relative asset paths (e.g. `./assets/arch.png` or `banner.png`)
 * against a base `/resolve/<rev>` URL while leaving absolute/data/anchor URLs intact.
 */
export function resolveMarkdownAssetUrl(
  rawUrl: string | undefined,
  baseResolveUrl?: string,
): string | undefined {
  if (!rawUrl) return rawUrl;
  const trimmed = rawUrl.trim();
  if (
    !trimmed ||
    !baseResolveUrl ||
    trimmed.startsWith("#") ||
    trimmed.startsWith("/") ||
    /^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(trimmed)
  ) {
    return rawUrl;
  }
  const cleanBase = baseResolveUrl.replace(/\/+$/, "");
  const cleanRel = trimmed.replace(/^\.\//, "");
  return `${cleanBase}/${cleanRel}`;
}
