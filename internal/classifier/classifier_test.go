package classifier

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestClassify_UnslothSplitGGUFEngramMMProj(t *testing.T) {
	c := New()
	files := []FileInput{
		{Path: "README.md", Size: 4096, OID: "r1"},
		{Path: "config.json", Size: 1024, OID: "c1"},
		{Path: "tokenizer.json", Size: 2048, OID: "t1"},
		{Path: "tokenizer_config.json", Size: 512, OID: "t2"},
		{Path: "LICENSE", Size: 1000, OID: "l1"},
		{Path: "imatrix.dat", Size: 50000, OID: "im1", LFS: true},
		// Multi-shard UD-Q4_K_XL
		{Path: "UD-Q4_K_XL/Qwen3-235B-A22B-UD-Q4_K_XL-00001-of-00004.gguf", Size: 30_000, OID: "q1", LFS: true},
		{Path: "UD-Q4_K_XL/Qwen3-235B-A22B-UD-Q4_K_XL-00002-of-00004.gguf", Size: 30_000, OID: "q2", LFS: true},
		{Path: "UD-Q4_K_XL/Qwen3-235B-A22B-UD-Q4_K_XL-00003-of-00004.gguf", Size: 30_000, OID: "q3", LFS: true},
		{Path: "UD-Q4_K_XL/Qwen3-235B-A22B-UD-Q4_K_XL-00004-of-00004.gguf", Size: 28_000, OID: "q4", LFS: true},
		// Multi-shard Q8_0 (folder-only quant tag on shards)
		{Path: "Q8_0/Qwen3-235B-A22B-00001-of-00002.gguf", Size: 100_000, OID: "q81", LFS: true},
		{Path: "Q8_0/Qwen3-235B-A22B-00002-of-00002.gguf", Size: 100_000, OID: "q82", LFS: true},
		// Engram / PLE files
		{Path: "engram/Qwen3-235B-A22B-engram-Q8_0.gguf_file", Size: 19_000, OID: "e1", LFS: true},
		{Path: "engram/Qwen3-235B-A22B-engram-BF16.gguf_file", Size: 38_000, OID: "e2", LFS: true},
		{Path: "Qwen3-235B-A22B-ple-Q5_1.gguf", Size: 14_000, OID: "e3", LFS: true},
		// MMProj files
		{Path: "mmproj-BF16.gguf", Size: 842, OID: "m1", LFS: true},
		{Path: "mmproj-F16.gguf", Size: 840, OID: "m2", LFS: true},
	}

	tree := c.Classify(RepoKindModel, files, "")

	if tree.Kind != RepoKindModel {
		t.Fatalf("expected kind %q, got %q", RepoKindModel, tree.Kind)
	}

	// Verify GGUF weight groups (engram and mmproj MUST NOT leak into Quants).
	if len(tree.Quants) != 2 {
		t.Fatalf("expected 2 quant groups, got %d: %+v", len(tree.Quants), tree.Quants)
	}
	if tree.Quants[0].Name != "UD-Q4_K_XL" || tree.Quants[0].ShardCount != 4 || tree.Quants[0].TotalSize != 118_000 || !tree.Quants[0].Recommended {
		t.Errorf("unexpected first quant group: %+v", tree.Quants[0])
	}
	if tree.Quants[1].Name != "Q8_0" || tree.Quants[1].ShardCount != 2 || tree.Quants[1].TotalSize != 200_000 || tree.Quants[1].Recommended {
		t.Errorf("unexpected second quant group: %+v", tree.Quants[1])
	}

	// Verify shard metadata on classified files.
	byPath := indexClassified(tree.Files)
	if f := byPath["UD-Q4_K_XL/Qwen3-235B-A22B-UD-Q4_K_XL-00003-of-00004.gguf"]; f.Category != CategoryGGUFWeight || f.ShardIndex != 3 || f.ShardTotal != 4 || f.Quant != "UD-Q4_K_XL" {
		t.Errorf("unexpected shard classification: %+v", f)
	}
	if f := byPath["Q8_0/Qwen3-235B-A22B-00002-of-00002.gguf"]; f.Category != CategoryGGUFWeight || f.ShardIndex != 2 || f.ShardTotal != 2 || f.Quant != "Q8_0" {
		t.Errorf("unexpected parent-folder quant classification: %+v", f)
	}

	// Verify Engrams.
	if len(tree.Engrams) != 3 {
		t.Fatalf("expected 3 engram groups, got %d: %+v", len(tree.Engrams), tree.Engrams)
	}
	engramNames := []string{tree.Engrams[0].Name, tree.Engrams[1].Name, tree.Engrams[2].Name}
	wantEngrams := []string{"Q5_1", "Q8_0", "BF16"}
	if !reflect.DeepEqual(engramNames, wantEngrams) {
		t.Errorf("expected engrams %v, got %v", wantEngrams, engramNames)
	}
	if f := byPath["engram/Qwen3-235B-A22B-engram-Q8_0.gguf_file"]; f.Category != CategoryGGUFEngram || f.GroupKey != "engram:Q8_0" {
		t.Errorf("unexpected engram file classification: %+v", f)
	}
	if f := byPath["Qwen3-235B-A22B-ple-Q5_1.gguf"]; f.Category != CategoryGGUFEngram || f.Quant != "Q5_1" {
		t.Errorf("unexpected ple file classification: %+v", f)
	}

	// Verify MMProjs.
	if len(tree.MMProjs) != 2 {
		t.Fatalf("expected 2 mmprojs, got %d: %+v", len(tree.MMProjs), tree.MMProjs)
	}
	if f := byPath["mmproj-BF16.gguf"]; f.Category != CategoryMMProj || f.Quant != "BF16" {
		t.Errorf("unexpected mmproj classification: %+v", f)
	}

	// Verify Metadata & Other.
	if len(tree.MetadataFiles) != 5 {
		t.Errorf("expected 5 metadata files, got %d: %v", len(tree.MetadataFiles), tree.MetadataFiles)
	}
	if tree.MetadataSize != 4096+1024+2048+512+1000 {
		t.Errorf("unexpected metadata size: %d", tree.MetadataSize)
	}
	if f := byPath["imatrix.dat"]; f.Category != CategoryOther {
		t.Errorf("expected imatrix.dat to be CategoryOther, got %s", f.Category)
	}
}

func TestClassify_StandardSingleFileGGUF(t *testing.T) {
	c := New()
	files := []FileInput{
		{Path: "Apple-OpenELM-Q4_K_M.gguf", Size: 4000}, // Contains "ple" in "Apple" — must NOT be engram!
		{Path: "Simple-LLM-Q8_0.gguf", Size: 8000},      // Contains "ple" in "Simple" — must NOT be engram!
		{Path: "Model-IQ4_XS.gguf", Size: 3500},
		{Path: "Model-UD-IQ2_XXS.gguf", Size: 2000},
		{Path: "Model-MXFP4.gguf", Size: 3800},
		{Path: "Model-TQ2_0.gguf", Size: 1800},
		{Path: "Model-TQ1_0.gguf", Size: 1500},
		{Path: "Model-BF16.gguf", Size: 16000},
		{Path: "Model-F16.gguf", Size: 15900},
		{Path: "Model-F32.gguf", Size: 32000},
		{Path: "README.md", Size: 200},
	}

	tree := c.Classify(RepoKindModel, files, "")

	if len(tree.Engrams) != 0 {
		t.Fatalf("expected 0 engrams (Apple/Simple must not trigger PLE), got %+v", tree.Engrams)
	}
	if len(tree.Quants) != 10 {
		t.Fatalf("expected 10 quant groups, got %d: %+v", len(tree.Quants), tree.Quants)
	}

	wantQuants := map[string]bool{
		"Q4_K_M":     true,
		"Q8_0":       true,
		"IQ4_XS":     true,
		"UD-IQ2_XXS": true,
		"MXFP4":      true,
		"TQ2_0":      true,
		"TQ1_0":      true,
		"BF16":       true,
		"F16":        true,
		"F32":        true,
	}
	var recommendedCount int
	for _, q := range tree.Quants {
		if !wantQuants[q.Name] {
			t.Errorf("unexpected quant name %q", q.Name)
		}
		if q.ShardCount != 1 {
			t.Errorf("expected ShardCount=1 for %q, got %d", q.Name, q.ShardCount)
		}
		if q.Recommended {
			recommendedCount++
			if q.Name != "Q4_K_M" {
				t.Errorf("expected Q4_K_M to be recommended, got %q", q.Name)
			}
		}
	}
	if recommendedCount != 1 {
		t.Errorf("expected exactly 1 recommended quant, got %d", recommendedCount)
	}
}

func TestClassify_VisionAudioDiffusionModel(t *testing.T) {
	c := New()
	files := []FileInput{
		{Path: "model_index.json", Size: 500},
		{Path: "README.md", Size: 1000},
		{Path: "tokenizer/vocab.json", Size: 400},
		{Path: "vae/config.json", Size: 300},
		{Path: "vae/diffusion_pytorch_model.safetensors", Size: 300_000},
		{Path: "unet/config.json", Size: 600},
		{Path: "unet/diffusion_pytorch_model.safetensors", Size: 2_000_000},
		{Path: "unet/diffusion_pytorch_model.fp16.safetensors", Size: 1_000_000},
		{Path: "text_encoder/config.json", Size: 400},
		{Path: "text_encoder/model.safetensors", Size: 500_000},
		{Path: "scheduler/scheduler_config.json", Size: 250},
		{Path: "feature_extractor/preprocessor_config.json", Size: 250},
		{Path: "audio_encoder/model.safetensors", Size: 400_000},
		{Path: "vocoder/model.onnx", Size: 120_000},
		{Path: "model-00001-of-00002.safetensors", Size: 900_000},
		{Path: "model-00002-of-00002.safetensors", Size: 850_000},
		{Path: "model.safetensors.index.json", Size: 700},
	}

	tree := c.Classify(RepoKindModel, files, "")

	compByKey := make(map[string]ComponentGroup)
	for _, cg := range tree.Components {
		compByKey[cg.Key] = cg
	}

	expected := map[string]struct {
		cat   FileCategory
		count int
	}{
		"vae":               {CategoryVision, 2},
		"unet":              {CategoryVision, 2}, // config.json + full safetensors
		"unet:fp16":         {CategoryVision, 1}, // fp16 variant separated because multiple precisions exist
		"scheduler":         {CategoryVision, 1},
		"feature_extractor": {CategoryVision, 1},
		"text_encoder":      {CategorySafetensors, 2},
		"safetensors":       {CategorySafetensors, 2},
		"audio_encoder":     {CategoryAudio, 1},
		"vocoder":           {CategoryAudio, 1},
	}

	for key, want := range expected {
		cg, ok := compByKey[key]
		if !ok {
			t.Errorf("missing component %q; got keys: %+v", key, tree.Components)
			continue
		}
		if cg.Category != want.cat {
			t.Errorf("component %q: expected category %q, got %q", key, want.cat, cg.Category)
		}
		if len(cg.Files) != want.count {
			t.Errorf("component %q: expected %d files, got %d (%v)", key, want.count, len(cg.Files), cg.Files)
		}
	}

	// Metadata should include root model_index.json, README.md, tokenizer/vocab.json, model.safetensors.index.json.
	if len(tree.MetadataFiles) != 4 {
		t.Errorf("expected 4 metadata files, got %d: %v", len(tree.MetadataFiles), tree.MetadataFiles)
	}
}

func TestClassify_DatasetWithYAMLConfigs(t *testing.T) {
	c := New()
	readme := `---
license: mit
configs:
  - config_name: python
    data_files:
      - split: train
        path: code/py/train-*.parquet
      - split: test
        path:
          - code/py/test-*.parquet
          - code/py/extra-test.jsonl
  - config_name: go
    data_files:
      train: code/go/train-*.parquet
---
# Code Dataset
`
	files := []FileInput{
		{Path: "README.md", Size: 500},
		{Path: "dataset_infos.json", Size: 300},
		{Path: "code/py/train-00000-of-00002.parquet", Size: 10_000},
		{Path: "code/py/train-00001-of-00002.parquet", Size: 12_000},
		{Path: "code/py/test-00000-of-00001.parquet", Size: 3_000},
		{Path: "code/py/extra-test.jsonl", Size: 1_500},
		{Path: "code/go/train-00000-of-00001.parquet", Size: 8_000},
		{Path: "scripts/build.py", Size: 400},
	}

	tree := c.Classify(RepoKindDataset, files, readme)

	if len(tree.Datasets) != 3 {
		t.Fatalf("expected 3 dataset groups, got %d: %+v", len(tree.Datasets), tree.Datasets)
	}

	// Sorted by Config then splitOrder (train < validation < test).
	if dg := tree.Datasets[0]; dg.Config != "go" || dg.Split != "train" || dg.TotalSize != 8_000 || len(dg.Files) != 1 {
		t.Errorf("unexpected dataset[0]: %+v", dg)
	}
	if dg := tree.Datasets[1]; dg.Config != "python" || dg.Split != "train" || dg.TotalSize != 22_000 || len(dg.Files) != 2 {
		t.Errorf("unexpected dataset[1]: %+v", dg)
	}
	if dg := tree.Datasets[2]; dg.Config != "python" || dg.Split != "test" || dg.TotalSize != 4_500 || len(dg.Files) != 2 {
		t.Errorf("unexpected dataset[2]: %+v", dg)
	}
	if len(tree.MetadataFiles) != 2 {
		t.Errorf("expected 2 metadata files, got %v", tree.MetadataFiles)
	}
	byPath := indexClassified(tree.Files)
	if byPath["scripts/build.py"].Category != CategoryOther {
		t.Errorf("expected scripts/build.py to be CategoryOther, got %s", byPath["scripts/build.py"].Category)
	}
}

func TestClassify_DatasetInferredSplits(t *testing.T) {
	c := New()
	files := []FileInput{
		{Path: "README.md", Size: 200},
		{Path: "LICENSE.txt", Size: 100},
		{Path: "data/train-00000-of-00002.parquet", Size: 50_000},
		{Path: "data/train-00001-of-00002.parquet", Size: 50_000},
		{Path: "data/validation-00000-of-00001.parquet", Size: 10_000},
		{Path: "en/test.jsonl", Size: 5_000},
		{Path: "fr/train/part-0000.arrow", Size: 7_000},
		{Path: "eval.csv", Size: 2_000},
		{Path: "archive/test-0000.tar.gz", Size: 9_000},
	}

	tree := c.Classify(RepoKindDataset, files, "# No frontmatter here")

	type key struct{ cfg, split string }
	got := make(map[key]DatasetGroup)
	for _, dg := range tree.Datasets {
		got[key{dg.Config, dg.Split}] = dg
	}

	checks := []struct {
		cfg, split string
		files      int
		size       int64
	}{
		{"default", "train", 2, 100_000},
		{"default", "validation", 1, 10_000},
		{"default", "eval", 1, 2_000},
		{"en", "test", 1, 5_000},
		{"fr", "train", 1, 7_000},
		{"archive", "test", 1, 9_000},
	}
	for _, ch := range checks {
		dg, ok := got[key{ch.cfg, ch.split}]
		if !ok {
			t.Errorf("missing dataset group %s/%s; got %+v", ch.cfg, ch.split, tree.Datasets)
			continue
		}
		if len(dg.Files) != ch.files || dg.TotalSize != ch.size {
			t.Errorf("dataset %s/%s: expected %d files / %d bytes, got %d / %d",
				ch.cfg, ch.split, ch.files, ch.size, len(dg.Files), dg.TotalSize)
		}
	}
}

func TestMatchGlob(t *testing.T) {
	tests := []struct {
		pattern string
		target  string
		want    bool
	}{
		{"*.gguf", "model.gguf", true},
		{"*.gguf", "dir/model.gguf", false},
		{"**/*.gguf", "model.gguf", true},
		{"**/*.gguf", "dir/model.gguf", true},
		{"**/*.gguf", "a/b/c/model.gguf", true},
		{"**/bar.gguf", "foobar.gguf", false},
		{"**/bar.gguf", "bar.gguf", true},
		{"**/bar.gguf", "a/bar.gguf", true},
		{"a/**/b.txt", "a/b.txt", true},
		{"a/**/b.txt", "a/x/y/b.txt", true},
		{"a/**/b.txt", "a/xb.txt", false},
		{"engram/**", "engram/Qwen3-engram-Q8_0.gguf_file", true},
		{"engram/**", "engram/sub/a.gguf", true},
		{"engram/**", "engram", false},
		{"**/*imatrix*", "imatrix.dat", true},
		{"**/*imatrix*", "sub/model-imatrix.gguf", true},
		{"model-?.gguf", "model-1.gguf", true},
		{"model-?.gguf", "model-12.gguf", false},
		{"model-?.gguf", "model-/.gguf", false},
		{"README.md", "readme.md", false}, // case-sensitive
		{"README.md", "README.md", true},
		{"data/train-*.parquet", "data/train-00000-of-00004.parquet", true},
		{"data/train-*.parquet", "data/test-00000-of-00004.parquet", false},
		{"**.gguf", "a/b/model.gguf", true},
		{"**", "anything/at/all.bin", true},
	}

	for _, tc := range tests {
		got := MatchGlob(tc.pattern, tc.target)
		if got != tc.want {
			t.Errorf("MatchGlob(%q, %q) = %v, want %v", tc.pattern, tc.target, got, tc.want)
		}
	}
}

func TestResolveSelection_Precedence(t *testing.T) {
	c := New()
	files := []FileInput{
		{Path: "README.md", Size: 100},
		{Path: "config.json", Size: 200},
		{Path: "UD-Q4_K_XL/Model-UD-Q4_K_XL-00001-of-00002.gguf", Size: 1000},
		{Path: "UD-Q4_K_XL/Model-UD-Q4_K_XL-00002-of-00002.gguf", Size: 1000},
		{Path: "Q8_0/Model-Q8_0.gguf", Size: 4000},
		{Path: "engram/Model-engram-Q8_0.gguf_file", Size: 500},
		{Path: "engram/Model-engram-BF16.gguf_file", Size: 900},
		{Path: "mmproj-BF16.gguf", Size: 300},
		{Path: "imatrix.dat", Size: 50},
		{Path: "extra/notes.txt", Size: 25},
		{Path: "extra/debug.log", Size: 10},
	}
	tree := c.Classify(RepoKindModel, files, "")

	tests := []struct {
		name      string
		spec      SelectionSpec
		wantPaths []string
		wantSize  int64
	}{
		{
			name: "semantic groups plus metadata",
			spec: SelectionSpec{
				Quants:       []string{"UD-Q4_K_XL"},
				EngramQuants: []string{"Q8_0"},
				MMProjFiles:  []string{"mmproj-BF16.gguf"},
				IncludeMeta:  true,
			},
			wantPaths: []string{
				"README.md",
				"UD-Q4_K_XL/Model-UD-Q4_K_XL-00001-of-00002.gguf",
				"UD-Q4_K_XL/Model-UD-Q4_K_XL-00002-of-00002.gguf",
				"config.json",
				"engram/Model-engram-Q8_0.gguf_file",
				"mmproj-BF16.gguf",
			},
			wantSize: 100 + 200 + 1000 + 1000 + 500 + 300,
		},
		{
			name: "include globs and explicit add overridden by exclude globs and explicit remove",
			spec: SelectionSpec{
				Quants:         []string{"UD-Q4_K_XL"},
				IncludeMeta:    true,
				IncludeGlobs:   []string{"extra/*"},
				ExplicitAdd:    []string{"imatrix.dat", "nonexistent.bin"},
				ExcludeGlobs:   []string{"**/*.log", "*imatrix*"},
				ExplicitRemove: []string{"UD-Q4_K_XL/Model-UD-Q4_K_XL-00002-of-00002.gguf", "README.md"},
			},
			wantPaths: []string{
				"UD-Q4_K_XL/Model-UD-Q4_K_XL-00001-of-00002.gguf",
				"config.json",
				"extra/notes.txt",
			},
			wantSize: 1000 + 200 + 25,
		},
		{
			name: "all files minus exclude globs",
			spec: SelectionSpec{
				AllFiles:     true,
				ExcludeGlobs: []string{"Q8_0/**", "engram/**", "extra/**"},
			},
			wantPaths: []string{
				"README.md",
				"UD-Q4_K_XL/Model-UD-Q4_K_XL-00001-of-00002.gguf",
				"UD-Q4_K_XL/Model-UD-Q4_K_XL-00002-of-00002.gguf",
				"config.json",
				"imatrix.dat",
				"mmproj-BF16.gguf",
			},
			wantSize: 100 + 1000 + 1000 + 200 + 50 + 300,
		},
		{
			name: "wildcard mmproj",
			spec: SelectionSpec{
				MMProjFiles: []string{"*"},
			},
			wantPaths: []string{"mmproj-BF16.gguf"},
			wantSize:  300,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := c.ResolveSelection(tree, tc.spec)
			if !reflect.DeepEqual(res.SelectedPaths, tc.wantPaths) {
				t.Errorf("SelectedPaths = %v, want %v", res.SelectedPaths, tc.wantPaths)
			}
			if res.FileCount != len(tc.wantPaths) {
				t.Errorf("FileCount = %d, want %d", res.FileCount, len(tc.wantPaths))
			}
			if res.TotalSize != tc.wantSize {
				t.Errorf("TotalSize = %d, want %d", res.TotalSize, tc.wantSize)
			}
			for _, p := range tc.wantPaths {
				if !res.SelectedSet[p] {
					t.Errorf("SelectedSet missing %q", p)
				}
			}
		})
	}
}

func TestResolveSelection_DatasetConfigAndSplitFilters(t *testing.T) {
	c := New()
	files := []FileInput{
		{Path: "README.md", Size: 100},
		{Path: "en/train-00000-of-00001.parquet", Size: 1000},
		{Path: "en/test-00000-of-00001.parquet", Size: 200},
		{Path: "fr/train-00000-of-00001.parquet", Size: 900},
		{Path: "fr/test-00000-of-00001.parquet", Size: 150},
	}
	tree := c.Classify(RepoKindDataset, files, "")

	// Config + Split intersection.
	res := c.ResolveSelection(tree, SelectionSpec{
		DatasetConfigs: []string{"en"},
		DatasetSplits:  []string{"train"},
		IncludeMeta:    true,
	})
	want := []string{"README.md", "en/train-00000-of-00001.parquet"}
	if !reflect.DeepEqual(res.SelectedPaths, want) || res.TotalSize != 1100 {
		t.Errorf("config+split: got %v (%d), want %v (1100)", res.SelectedPaths, res.TotalSize, want)
	}

	// Config only selects all splits of that config.
	res2 := c.ResolveSelection(tree, SelectionSpec{
		DatasetConfigs: []string{"fr"},
	})
	want2 := []string{"fr/test-00000-of-00001.parquet", "fr/train-00000-of-00001.parquet"}
	if !reflect.DeepEqual(res2.SelectedPaths, want2) || res2.TotalSize != 1050 {
		t.Errorf("config only: got %v (%d), want %v (1050)", res2.SelectedPaths, res2.TotalSize, want2)
	}

	// Split only selects that split across all configs.
	res3 := c.ResolveSelection(tree, SelectionSpec{
		DatasetSplits: []string{"test"},
	})
	want3 := []string{"en/test-00000-of-00001.parquet", "fr/test-00000-of-00001.parquet"}
	if !reflect.DeepEqual(res3.SelectedPaths, want3) || res3.TotalSize != 350 {
		t.Errorf("split only: got %v (%d), want %v (350)", res3.SelectedPaths, res3.TotalSize, want3)
	}
}

func TestResolveSelection_ComponentsAndEdgeCases(t *testing.T) {
	c := New()

	// Empty tree returns non-nil slices and zero totals.
	empty := c.Classify("", nil, "")
	if empty.Kind != RepoKindModel || empty.TotalSize != 0 || empty.Files == nil || empty.Quants == nil || empty.Engrams == nil || empty.MMProjs == nil || empty.Components == nil || empty.Datasets == nil || empty.MetadataFiles == nil {
		t.Fatalf("unexpected empty tree: %+v", empty)
	}
	emptyRes := c.ResolveSelection(empty, SelectionSpec{AllFiles: true})
	if emptyRes.FileCount != 0 || emptyRes.TotalSize != 0 || emptyRes.SelectedPaths == nil {
		t.Fatalf("unexpected empty selection: %+v", emptyRes)
	}

	// Malformed YAML frontmatter falls back cleanly to path inference.
	badReadme := "---\nconfigs: [unterminated\n---\n# broken"
	dsTree := c.Classify(RepoKindDataset, []FileInput{
		{Path: "data/train-00000-of-00001.parquet", Size: 1234},
	}, badReadme)
	if len(dsTree.Datasets) != 1 || dsTree.Datasets[0].Config != "default" || dsTree.Datasets[0].Split != "train" {
		t.Fatalf("expected fallback inference on malformed YAML, got %+v", dsTree.Datasets)
	}

	// Parent folder UD- prefix combines with basename quant.
	udTree := c.Classify(RepoKindModel, []FileInput{
		{Path: "UD-Q4_K_XL/Qwen3-Q4_K_XL-00001-of-00002.gguf", Size: 500},
		{Path: "UD-Q4_K_XL/Qwen3-Q4_K_XL-00002-of-00002.gguf", Size: 500},
		{Path: "vae/diffusion_pytorch_model.safetensors", Size: 200},
		{Path: "audio_encoder/model.safetensors", Size: 300},
		{Path: "vision_encoder.onnx", Size: 150},
		{Path: "model.bin", Size: 400},
	}, "")
	if len(udTree.Quants) != 1 || udTree.Quants[0].Name != "UD-Q4_K_XL" || udTree.Quants[0].ShardCount != 2 {
		t.Fatalf("expected UD-Q4_K_XL quant from parent+basename, got %+v", udTree.Quants)
	}

	compSel := c.ResolveSelection(udTree, SelectionSpec{
		Components: []string{"vae", "audio_encoder"},
	})
	wantComp := []string{"audio_encoder/model.safetensors", "vae/diffusion_pytorch_model.safetensors"}
	if !reflect.DeepEqual(compSel.SelectedPaths, wantComp) || compSel.TotalSize != 500 {
		t.Fatalf("component selection = %v (%d), want %v (500)", compSel.SelectedPaths, compSel.TotalSize, wantComp)
	}

	// SelectionSpec JSON schema check.
	orig := SelectionSpec{
		AllFiles:       false,
		Quants:         []string{"UD-Q4_K_XL"},
		EngramQuants:   []string{"Q8_0"},
		MMProjFiles:    []string{"*"},
		Components:     []string{"vae"},
		DatasetConfigs: []string{"default"},
		DatasetSplits:  []string{"train"},
		IncludeMeta:    true,
		IncludeGlobs:   []string{"*.json"},
		ExcludeGlobs:   []string{"*imatrix*"},
		ExplicitAdd:    []string{"extra.txt"},
		ExplicitRemove: []string{"README.md"},
	}
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("json.Marshal(SelectionSpec): %v", err)
	}
	var decoded SelectionSpec
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(SelectionSpec): %v", err)
	}
	if !reflect.DeepEqual(orig, decoded) {
		t.Fatalf("SelectionSpec JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", decoded, orig)
	}
}

func indexClassified(files []ClassifiedFile) map[string]ClassifiedFile {
	m := make(map[string]ClassifiedFile, len(files))
	for _, f := range files {
		m[f.Path] = f
	}
	return m
}
