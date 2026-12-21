import { describe, expect, it } from "vitest";
import { resolveMarkdownAssetUrl, stripYamlFrontmatter } from "./markdown";

describe("markdown helpers", () => {
  it("strips leading YAML frontmatter from Hugging Face model cards", () => {
    const raw = `---\nlicense: apache-2.0\ntags:\n  - gguf\n---\n\n# Model Card\n\nHello world\n---\nSection 2`;
    expect(stripYamlFrontmatter(raw)).toBe("# Model Card\n\nHello world\n---\nSection 2");
  });

  it("leaves markdown without frontmatter untouched", () => {
    const raw = "# Plain README\n\n---\n\nBody text";
    expect(stripYamlFrontmatter(raw)).toBe(raw);
  });

  it("resolves relative image paths against base resolve URL", () => {
    const base = "https://huggingface.co/unsloth/Qwen4-35B-A3B-GGUF/resolve/main";
    expect(resolveMarkdownAssetUrl("./assets/bench.png", base)).toBe(
      `${base}/assets/bench.png`,
    );
    expect(resolveMarkdownAssetUrl("banner.svg", base)).toBe(`${base}/banner.svg`);
    expect(resolveMarkdownAssetUrl("https://example.com/img.png", base)).toBe(
      "https://example.com/img.png",
    );
    expect(resolveMarkdownAssetUrl("#usage", base)).toBe("#usage");
  });
});
