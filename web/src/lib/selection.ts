import type { ClassifiedFile, ClassifiedTree, SelectionSpec } from "./api";

export interface ResolvedSelection {
  selectedPaths: string[];
  selectedSet: Set<string>;
  totalSize: number;
  fileCount: number;
}

// Exact TypeScript mirror of Deepwell's Go classifier.MatchGlob:
// - `*`  matches zero or more non-`/` characters
// - `**` matches zero or more characters including `/` (including nested directories)
// - `?`  matches any single non-`/` character
export function matchGlob(pattern: string, target: string): boolean {
  const pChars = Array.from(pattern);
  const tChars = Array.from(target);
  const pLen = pChars.length;
  const tLen = tChars.length;

  const memo = new Uint8Array((pLen + 1) * (tLen + 1));

  const match = (pi: number, ti: number): boolean => {
    const idx = pi * (tLen + 1) + ti;
    if (memo[idx] !== 0) {
      return memo[idx] === 2;
    }

    let res = false;

    if (pi === pLen && ti === tLen) {
      res = true;
    } else if (pi === pLen) {
      res = false;
    } else if (
      pi + 2 < pLen &&
      pChars[pi] === "*" &&
      pChars[pi + 1] === "*" &&
      pChars[pi + 2] === "/" &&
      (pi === 0 || pChars[pi - 1] === "/")
    ) {
      if (match(pi + 3, ti)) {
        res = true;
      } else {
        for (let k = ti; k < tLen; k++) {
          if (tChars[k] === "/") {
            if (match(pi, k + 1)) {
              res = true;
            }
            break;
          }
        }
      }
    } else if (pi + 1 < pLen && pChars[pi] === "*" && pChars[pi + 1] === "*") {
      if (match(pi + 2, ti)) {
        res = true;
      } else if (ti < tLen && match(pi, ti + 1)) {
        res = true;
      }
    } else if (pChars[pi] === "*") {
      if (match(pi + 1, ti)) {
        res = true;
      } else if (ti < tLen && tChars[ti] !== "/" && match(pi, ti + 1)) {
        res = true;
      }
    } else if (pChars[pi] === "?") {
      if (ti < tLen && tChars[ti] !== "/") {
        res = match(pi + 1, ti + 1);
      }
    } else {
      if (ti < tLen && pChars[pi] === tChars[ti]) {
        res = match(pi + 1, ti + 1);
      }
    }

    memo[idx] = res ? 2 : 1;
    return res;
  };

  return match(0, 0);
}

/**
 * Evaluates a SelectionSpec against a ClassifiedTree using the exact same
 * precedence as the Go backend:
 *   (semantic groups + include_meta) UNION include_globs UNION explicit_add
 *   MINUS exclude_globs MINUS explicit_remove
 */
export function resolveSelection(tree: ClassifiedTree, spec: SelectionSpec): ResolvedSelection {
  const files = tree.files ?? [];
  const fileByPath = new Map<string, ClassifiedFile>();
  for (const f of files) {
    fileByPath.set(f.path, f);
  }

  const selected = new Set<string>();

  if (spec.all_files) {
    for (const f of files) {
      selected.add(f.path);
    }
  } else {
    // 1. GGUF Quants
    if (spec.quants && spec.quants.length > 0) {
      const want = new Set(spec.quants);
      for (const qg of tree.quants ?? []) {
        if (want.has("*") || want.has(qg.name)) {
          for (const p of qg.files) selected.add(p);
        }
      }
    }

    // 2. Engram Quants
    if (spec.engram_quants && spec.engram_quants.length > 0) {
      const want = new Set(spec.engram_quants);
      for (const eg of tree.engrams ?? []) {
        if (want.has("*") || want.has(eg.name) || want.has(`engram:${eg.name}`)) {
          for (const p of eg.files) selected.add(p);
        }
      }
    }

    // 3. MMProj files
    if (spec.mmproj_files && spec.mmproj_files.length > 0) {
      const want = new Set(spec.mmproj_files);
      for (const mp of tree.mmprojs ?? []) {
        if (want.has("*") || want.has(mp.path) || want.has(mp.name)) {
          selected.add(mp.path);
        }
      }
    }

    // 4. Components
    if (spec.components && spec.components.length > 0) {
      const want = new Set(spec.components);
      for (const cg of tree.components ?? []) {
        if (want.has("*") || want.has(cg.key)) {
          for (const p of cg.files) selected.add(p);
        }
      }
    }

    // 5. Dataset configs & splits
    if (
      (spec.dataset_configs && spec.dataset_configs.length > 0) ||
      (spec.dataset_splits && spec.dataset_splits.length > 0)
    ) {
      const wantCfg = new Set(spec.dataset_configs ?? []);
      const wantSplit = new Set(spec.dataset_splits ?? []);
      for (const dg of tree.datasets ?? []) {
        const cfgOK = wantCfg.size === 0 || wantCfg.has("*") || wantCfg.has(dg.config);
        const splitKey = `${dg.config}/${dg.split}`;
        const groupKey = `config:${dg.config}/split:${dg.split}`;
        const splitOK =
          wantSplit.size === 0 ||
          wantSplit.has("*") ||
          wantSplit.has(dg.split) ||
          wantSplit.has(splitKey) ||
          wantSplit.has(groupKey);
        if (cfgOK && splitOK) {
          for (const p of dg.files) selected.add(p);
        }
      }
    }

    // 6. Essential Metadata
    if (spec.include_meta) {
      for (const p of tree.metadata_files ?? []) {
        selected.add(p);
      }
    }
  }

  // UNION include_globs
  for (const glob of spec.include_globs ?? []) {
    const trimmed = glob.trim();
    if (!trimmed) continue;
    for (const f of files) {
      if (matchGlob(trimmed, f.path)) {
        selected.add(f.path);
      }
    }
  }

  // UNION explicit_add
  for (const p of spec.explicit_add ?? []) {
    if (fileByPath.has(p)) {
      selected.add(p);
    }
  }

  // MINUS exclude_globs
  for (const glob of spec.exclude_globs ?? []) {
    const trimmed = glob.trim();
    if (!trimmed) continue;
    for (const p of Array.from(selected)) {
      if (matchGlob(trimmed, p)) {
        selected.delete(p);
      }
    }
  }

  // MINUS explicit_remove
  for (const p of spec.explicit_remove ?? []) {
    selected.delete(p);
  }

  const selectedPaths = Array.from(selected).sort();
  let totalSize = 0;
  for (const p of selectedPaths) {
    totalSize += fileByPath.get(p)?.size ?? 0;
  }

  return {
    selectedPaths,
    selectedSet: selected,
    totalSize,
    fileCount: selectedPaths.length,
  };
}

/**
 * Builds a sensible initial SelectionSpec for a freshly inspected repository:
 * - GGUF repos: picks the recommended quant (or first quant) + first engram if present + first mmproj if present + metadata
 * - Component repos: selects all detected components + metadata
 * - Datasets: selects all dataset splits + metadata
 * - Fallback: selects all files if no semantic groups were detected
 */
export function buildDefaultSelection(tree: ClassifiedTree): SelectionSpec {
  const quants = tree.quants ?? [];
  const engrams = tree.engrams ?? [];
  const mmprojs = tree.mmprojs ?? [];
  const components = tree.components ?? [];
  const datasets = tree.datasets ?? [];

  if (quants.length > 0) {
    const rec = quants.find((q) => q.recommended) ?? quants[0];
    const spec: SelectionSpec = {
      all_files: false,
      quants: [rec.name],
      include_meta: true,
    };
    if (engrams.length > 0) {
      const preferredEngram =
        engrams.find((e) => e.name === "Q8_0") ?? engrams[0];
      spec.engram_quants = [preferredEngram.name];
    }
    if (mmprojs.length > 0) {
      const preferredMMProj =
        mmprojs.find((m) => /bf16|f16/i.test(m.name)) ?? mmprojs[0];
      spec.mmproj_files = [preferredMMProj.path];
    }
    return spec;
  }

  if (datasets.length > 0) {
    return {
      all_files: false,
      dataset_splits: datasets.map((d) => `${d.config}/${d.split}`),
      include_meta: true,
    };
  }

  if (components.length > 0) {
    const basalt = components.filter((c) => c.category === "basalt");
    if (basalt.length > 0) {
      const preferred =
        basalt.find((b) => /nvfp4/i.test(b.label)) ??
        [...basalt].sort((a, b) => a.total_size - b.total_size)[0];
      return {
        all_files: false,
        components: [preferred.key],
        include_meta: true,
      };
    }

    const strata = components.filter((c) => c.category === "strata");
    if (strata.length > 0) {
      const primary =
        strata.find((s) => /^balanced/i.test(s.label)) ??
        strata.find((s) => /^compact/i.test(s.label)) ??
        [...strata].sort((a, b) => a.total_size - b.total_size)[0];
      return {
        all_files: false,
        components: [primary.key],
        include_meta: true,
      };
    }

    return {
      all_files: false,
      components: components.map((c) => c.key),
      include_meta: true,
    };
  }

  return {
    all_files: true,
    include_meta: true,
  };
}

export function parseSelectionJSON(
  raw: string | null | undefined,
  fallbackTree?: ClassifiedTree,
): SelectionSpec {
  if (raw) {
    try {
      const parsed = JSON.parse(raw) as Partial<SelectionSpec>;
      if (parsed && typeof parsed === "object") {
        return {
          all_files: Boolean(parsed.all_files),
          quants: parsed.quants ?? [],
          engram_quants: parsed.engram_quants ?? [],
          mmproj_files: parsed.mmproj_files ?? [],
          components: parsed.components ?? [],
          dataset_configs: parsed.dataset_configs ?? [],
          dataset_splits: parsed.dataset_splits ?? [],
          include_meta: parsed.include_meta ?? true,
          include_globs: parsed.include_globs ?? [],
          exclude_globs: parsed.exclude_globs ?? [],
          explicit_add: parsed.explicit_add ?? [],
          explicit_remove: parsed.explicit_remove ?? [],
        };
      }
    } catch {
      // fall through
    }
  }
  return fallbackTree ? buildDefaultSelection(fallbackTree) : { all_files: false, include_meta: true };
}
