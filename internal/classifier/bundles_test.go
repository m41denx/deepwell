package classifier

import "testing"

func TestClassifyStrataBasaltAndDSparkBundles(t *testing.T) {
	c := New()

	// 1. Basalt NVFP4 / MXFP8 packs
	basaltTree := c.Classify(RepoKindModel, []FileInput{
		{Path: "README.md", Size: 1024},
		{Path: "LICENSE", Size: 512},
		{Path: "Qwen4-35B-A3B-NVFP4.basalt", Size: 34_000_000_000, LFS: true},
		{Path: "Qwen4-35B-A3B-MXFP8.basalt", Size: 61_000_000_000, LFS: true},
	}, "")
	if len(basaltTree.Components) != 2 {
		t.Fatalf("expected 2 basalt component groups, got %d: %+v", len(basaltTree.Components), basaltTree.Components)
	}
	for _, cg := range basaltTree.Components {
		if cg.Category != CategoryBasalt {
			t.Errorf("expected CategoryBasalt, got %s (%s)", cg.Category, cg.Key)
		}
	}

	// 2. Strata bundles + PLE-Q4.gguf + tokenizer/
	strataTree := c.Classify(RepoKindModel, []FileInput{
		{Path: "Qwen4-35B-A3B-Balanced-v3.strata", Size: 24_000_000_000, LFS: true},
		{Path: "Qwen4-35B-A3B-Compact.strata", Size: 11_000_000_000, LFS: true},
		{Path: "Qwen4-35B-A3B-MTP.strata", Size: 375_000_000, LFS: true},
		{Path: "Qwen4-35B-A3B-Vision.strata", Size: 893_000_000, LFS: true},
		{Path: "Qwen4-35B-A3B-PLE-Q4.gguf", Size: 11_500_000_000, LFS: true},
		{Path: "tokenizer/tokenizer.json", Size: 13_000_000},
		{Path: "SHA256SUMS.txt", Size: 752},
	}, "")
	if len(strataTree.Engrams) != 1 || strataTree.Engrams[0].Name != "Q4" {
		t.Fatalf("expected PLE-Q4 engram group, got %+v", strataTree.Engrams)
	}
	strataCount := 0
	for _, cg := range strataTree.Components {
		if cg.Category == CategoryStrata {
			strataCount++
		}
	}
	if strataCount != 4 {
		t.Fatalf("expected 4 strata component groups, got %d: %+v", strataCount, strataTree.Components)
	}

	// 3. DSpark speculators & RAD bundles
	dsparkTree := c.Classify(RepoKindModel, []FileInput{
		{Path: "Qwen3.6-35B-A3B-speculator.dspark-BF16.gguf", Size: 1_900_000_000, LFS: true},
		{Path: "Qwen3.6-35B-A3B-speculator.dspark-Q8_0.gguf", Size: 1_000_000_000, LFS: true},
		{Path: "model-iq2xxs-dspark.rad", Size: 270_000_000_000, LFS: true},
		{Path: "model-iq2xxs-dspark.rad.sha256", Size: 116},
		{Path: "model-iq2xxs-dspark.recipe", Size: 58_000},
	}, "")
	dsparkCount := 0
	for _, cg := range dsparkTree.Components {
		if cg.Category == CategoryDSpark {
			dsparkCount++
		}
	}
	if dsparkCount != 3 {
		t.Fatalf("expected 3 dspark groups (BF16, Q8_0, RAD-Bundle), got %d: %+v", dsparkCount, dsparkTree.Components)
	}
}
