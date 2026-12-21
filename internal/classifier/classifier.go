package classifier

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultClassifier is the standard clean-room implementation of FileClassifier.
type DefaultClassifier struct{}

// New returns a new DefaultClassifier.
func New() *DefaultClassifier {
	return &DefaultClassifier{}
}

// Compile-time interface check.
var _ FileClassifier = (*DefaultClassifier)(nil)

var (
	// Matches split shard suffixes like -00001-of-00004.gguf, -00001-of-00004.gguf_file,
	// -00001-of-00004.safetensors, -00001-of-00004.bin, -00000-of-00004.parquet.
	ggufShardRe  = regexp.MustCompile(`(?i)-(\d{4,5})-of-(\d{4,5})\.(?:gguf|gguf_file)$`)
	anyShardRe   = regexp.MustCompile(`(?i)-(\d{4,5})-of-(\d{4,5})(?:\.[^./]+)+$`)
	pleTokenRe   = regexp.MustCompile(`(?i)(?:^|[-_./ ])ple(?:$|[-_./ ])`)
	precisionRe  = regexp.MustCompile(`(?i)(?:^|[-_.])(fp16|bf16|fp8|fp32|nvfp4|mxfp8|fp4)(?:$|[-_.])`)
	quantTokenRe = regexp.MustCompile(
		`(?i)(?:^|[-_./ ])((?:UD-)?(?:IQ[1-4]_(?:XXS|XS|S|M|NL)|Q[2-8]_K(?:_(?:XXS|XS|S|M|L|XL))?|Q[458]_[01](?:_\d+_\d+)?|TQ[12]_0|NVFP4|MXFP8|MXFP4(?:_MOE)?|STQ|BF16|F16|F32|FP16|FP32|FP8|FP4|Q[2-8]))(?:$|[-_./ ])`,
	)
	strataVariantRe = regexp.MustCompile(`(?i)(?:^|[-_.])(ultra|balanced(?:-v\d+)?|compact(?:-v\d+)?|d?mtp\d*(?:-ptq-[a-f0-9]+)?|vision|loop|q\d+)(?:$|[-_.])`)
)

// recommendedQuantOrder defines the priority order for flagging a single
// recommended GGUF quantization group.
var recommendedQuantOrder = []string{
	"UD-Q4_K_XL",
	"UD-Q4_K_M",
	"Q4_K_M",
	"Q4_K_S",
	"Q5_K_M",
	"Q8_0",
}

// knownDatasetSplits lists standard Hugging Face dataset split names.
var knownDatasetSplits = map[string]bool{
	"train":        true,
	"test":         true,
	"validation":   true,
	"valid":        true,
	"val":          true,
	"dev":          true,
	"eval":         true,
	"unsupervised": true,
}

// datasetDataExts lists file extensions recognized as dataset data shards.
var datasetDataExts = []string{
	".parquet",
	".jsonl.gz",
	".jsonl.zst",
	".jsonl.bz2",
	".jsonl.xz",
	".jsonl",
	".json.gz",
	".json.zst",
	".arrow",
	".csv.gz",
	".csv.zst",
	".csv",
	".tsv.gz",
	".tsv",
	".tar.gz",
	".tar.zst",
	".tar.bz2",
	".tar.xz",
	".tgz",
	".tar",
}

// Classify analyzes a repository file listing and optional README.md content
// into a deterministic ClassifiedTree.
func (c *DefaultClassifier) Classify(kind string, files []FileInput, readme string) ClassifiedTree {
	normKind := strings.ToLower(strings.TrimSpace(kind))
	if normKind == "" {
		normKind = RepoKindModel
	}

	tree := ClassifiedTree{
		Kind:          normKind,
		Files:         make([]ClassifiedFile, 0, len(files)),
		Quants:        []QuantGroup{},
		Engrams:       []EngramGroup{},
		MMProjs:       []MMProjGroup{},
		Components:    []ComponentGroup{},
		Datasets:      []DatasetGroup{},
		MetadataFiles: []string{},
	}

	if len(files) == 0 {
		return tree
	}

	// Copy and sort input files deterministically by path.
	sorted := make([]FileInput, len(files))
	copy(sorted, files)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Path < sorted[j].Path
	})

	if normKind == RepoKindDataset {
		classifyDataset(&tree, sorted, readme)
		return tree
	}

	classifyModel(&tree, sorted)
	return tree
}

func classifyModel(tree *ClassifiedTree, files []FileInput) {
	// Pre-scan component folders to detect whether a folder has multiple
	// distinct precision variants (e.g., both full and fp16 weights).
	folderPrecisions := detectFolderPrecisions(files)

	quantMap := make(map[string]*QuantGroup)
	quantFiles := make(map[string][]ClassifiedFile)

	engramMap := make(map[string]*EngramGroup)
	engramFiles := make(map[string][]ClassifiedFile)

	compMap := make(map[string]*ComponentGroup)

	for _, f := range files {
		tree.TotalSize += f.Size
		cf := classifyModelFile(f, folderPrecisions)
		tree.Files = append(tree.Files, cf)

		switch cf.Category {
		case CategoryGGUFEngram:
			name := cf.Quant
			if name == "" {
				name = "default"
			}
			eg, ok := engramMap[name]
			if !ok {
				eg = &EngramGroup{Name: name}
				engramMap[name] = eg
			}
			eg.TotalSize += cf.Size
			engramFiles[name] = append(engramFiles[name], cf)

		case CategoryMMProj:
			tree.MMProjs = append(tree.MMProjs, MMProjGroup{
				Path: cf.Path,
				Name: path.Base(cleanRelPath(cf.Path)),
				Size: cf.Size,
			})

		case CategoryGGUFWeight:
			name := cf.Quant
			if name == "" {
				name = "default"
			}
			qg, ok := quantMap[name]
			if !ok {
				qg = &QuantGroup{Name: name}
				quantMap[name] = qg
			}
			qg.TotalSize += cf.Size
			quantFiles[name] = append(quantFiles[name], cf)

		case CategoryStrata, CategoryBasalt, CategoryDSpark, CategoryVision, CategoryAudio, CategorySafetensors:
			key := cf.GroupKey
			if key == "" {
				key = string(cf.Category)
			}
			cg, ok := compMap[key]
			if !ok {
				cg = &ComponentGroup{
					Key:      key,
					Label:    formatComponentLabel(key),
					Category: cf.Category,
				}
				compMap[key] = cg
			}
			cg.Files = append(cg.Files, cf.Path)
			cg.TotalSize += cf.Size

		case CategoryMetadata:
			tree.MetadataFiles = append(tree.MetadataFiles, cf.Path)
			tree.MetadataSize += cf.Size
		}
	}

	// Finalize QuantGroups with shard-ordered file lists.
	for name, qg := range quantMap {
		list := quantFiles[name]
		sortShardedFiles(list)
		qg.Files = make([]string, len(list))
		for i, cf := range list {
			qg.Files[i] = cf.Path
		}
		qg.ShardCount = len(qg.Files)
		tree.Quants = append(tree.Quants, *qg)
	}
	sort.Slice(tree.Quants, func(i, j int) bool {
		if tree.Quants[i].TotalSize != tree.Quants[j].TotalSize {
			return tree.Quants[i].TotalSize < tree.Quants[j].TotalSize
		}
		return tree.Quants[i].Name < tree.Quants[j].Name
	})
	markRecommendedQuant(tree.Quants)

	// Finalize EngramGroups with shard-ordered file lists.
	for name, eg := range engramMap {
		list := engramFiles[name]
		sortShardedFiles(list)
		eg.Files = make([]string, len(list))
		for i, cf := range list {
			eg.Files[i] = cf.Path
		}
		tree.Engrams = append(tree.Engrams, *eg)
	}
	sort.Slice(tree.Engrams, func(i, j int) bool {
		if tree.Engrams[i].TotalSize != tree.Engrams[j].TotalSize {
			return tree.Engrams[i].TotalSize < tree.Engrams[j].TotalSize
		}
		return tree.Engrams[i].Name < tree.Engrams[j].Name
	})

	// Finalize MMProjs.
	sort.Slice(tree.MMProjs, func(i, j int) bool {
		if tree.MMProjs[i].Size != tree.MMProjs[j].Size {
			return tree.MMProjs[i].Size < tree.MMProjs[j].Size
		}
		return tree.MMProjs[i].Path < tree.MMProjs[j].Path
	})

	// Finalize ComponentGroups.
	for _, cg := range compMap {
		sort.Strings(cg.Files)
		tree.Components = append(tree.Components, *cg)
	}
	sort.Slice(tree.Components, func(i, j int) bool {
		if tree.Components[i].Category != tree.Components[j].Category {
			return tree.Components[i].Category < tree.Components[j].Category
		}
		return tree.Components[i].Key < tree.Components[j].Key
	})

	sort.Strings(tree.MetadataFiles)
}

func classifyModelFile(f FileInput, folderPrecisions map[string]int) ClassifiedFile {
	cf := ClassifiedFile{
		Path:     f.Path,
		Size:     f.Size,
		OID:      f.OID,
		LFS:      f.LFS,
		Category: CategoryOther,
	}

	rel := cleanRelPath(f.Path)
	lowerRel := strings.ToLower(rel)
	base := path.Base(rel)
	lowerBase := strings.ToLower(base)

	isGGUF := strings.HasSuffix(lowerBase, ".gguf")
	isGGUFFile := strings.HasSuffix(lowerBase, ".gguf_file")
	isStrata := strings.HasSuffix(lowerBase, ".strata")
	isBasalt := strings.HasSuffix(lowerBase, ".basalt")
	isRadBundle := strings.HasSuffix(lowerBase, ".rad") ||
		strings.HasSuffix(lowerBase, ".rad.sha256") ||
		strings.HasSuffix(lowerBase, ".recipe")

	// 1. Basalt single-file / multi-pack NVFP4, MXFP8, IQ, DSpark packs (*.basalt).
	if isBasalt {
		variant := extractBasaltVariant(base)
		cf.Category = CategoryBasalt
		cf.Quant = extractQuant(rel)
		cf.GroupKey = "basalt:" + variant
		return cf
	}

	// 2. Strata bundle files (*.strata) and sharded strata-*.safetensors bundles.
	if isStrata {
		variant := extractStrataVariant(base)
		cf.Category = CategoryStrata
		cf.GroupKey = "strata:" + variant
		return cf
	}
	if strings.HasPrefix(lowerBase, "strata-") && strings.HasSuffix(lowerBase, ".safetensors") {
		cf.Category = CategoryStrata
		switch {
		case strings.Contains(lowerBase, "mtp"):
			cf.GroupKey = "strata:MTP"
		case strings.Contains(lowerBase, "vision"):
			cf.GroupKey = "strata:Vision"
		default:
			cf.GroupKey = "strata:Weights"
		}
		return cf
	}

	// 3. DSpark speculators / drafters (*dspark*.gguf, *.rad, *.recipe).
	if isRadBundle || (isGGUF && strings.Contains(lowerBase, "dspark")) {
		variant := extractDSparkVariant(rel, base)
		cf.Category = CategoryDSpark
		cf.Quant = extractQuant(rel)
		cf.GroupKey = "dspark:" + variant
		return cf
	}

	// 4. Engram / PLE detection (MUST run before general GGUF weight detection).
	if (isGGUF || isGGUFFile) && isEngramPath(rel, lowerBase) {
		idx, total := parseGGUFShard(rel)
		quant := extractQuant(rel)
		if quant == "" {
			quant = "default"
		}
		cf.Category = CategoryGGUFEngram
		cf.Quant = quant
		cf.GroupKey = "engram:" + quant
		cf.ShardIndex = idx
		cf.ShardTotal = total
		return cf
	}

	// 5. MMProj detection.
	if isGGUF && strings.Contains(lowerBase, "mmproj") {
		cf.Category = CategoryMMProj
		cf.Quant = extractQuant(rel)
		cf.GroupKey = "mmproj:" + base
		return cf
	}

	// 6. Remaining GGUF weight files & multi-shard grouping.
	if isGGUF {
		idx, total := parseGGUFShard(rel)
		quant := extractQuant(rel)
		if quant == "" {
			quant = fallbackGGUFGroupName(base)
		}
		cf.Category = CategoryGGUFWeight
		cf.Quant = quant
		cf.GroupKey = quant
		cf.ShardIndex = idx
		cf.ShardTotal = total
		return cf
	}

	// 4. Component folder detection (vae/, text_encoder*, unet/, transformer/,
	// scheduler/, image_encoder/, vision*, audio*, vocoder/, codec/, feature_extractor/).
	if dir, rest, hasDir := strings.Cut(rel, "/"); hasDir && rest != "" {
		lowerDir := strings.ToLower(dir)
		if cat, ok := classifyComponentDir(lowerDir); ok {
			cf.Category = cat
			key := lowerDir
			if isWeightAsset(lowerBase) && folderPrecisions[lowerDir] > 1 {
				if prec := extractPrecision(lowerBase); prec != "" {
					key = lowerDir + ":" + prec
				}
			}
			cf.GroupKey = key
			idx, total := parseAnyShard(rel)
			cf.ShardIndex = idx
			cf.ShardTotal = total
			return cf
		}
	}

	// 5. Essential metadata files (root-level configs, tokenizers, README, LICENSE, indexes).
	if isEssentialMetadata(rel, lowerRel, lowerBase) {
		cf.Category = CategoryMetadata
		cf.GroupKey = "metadata"
		return cf
	}

	// 6. Non-GGUF weight assets outside recognized component folders (*.safetensors, *.onnx, *.bin).
	if isWeightAsset(lowerBase) {
		idx, total := parseAnyShard(rel)
		cf.ShardIndex = idx
		cf.ShardTotal = total
		cat, key := classifyStandaloneWeight(rel, lowerBase)
		cf.Category = cat
		cf.GroupKey = key
		return cf
	}

	return cf
}

// isEngramPath reports whether a .gguf / .gguf_file path is an engram or PLE table.
func isEngramPath(rel, lowerBase string) bool {
	// Check directory segments for "engram", "engrams", or "ple".
	dir := path.Dir(rel)
	if dir != "." && dir != "" {
		for _, seg := range strings.Split(strings.ToLower(dir), "/") {
			if seg == "engram" || seg == "engrams" || seg == "ple" {
				return true
			}
		}
	}
	// Check filename for "engram" or token-bounded "ple".
	if strings.Contains(lowerBase, "engram") {
		return true
	}
	stem := stripGGUFExt(lowerBase)
	return pleTokenRe.MatchString(stem)
}

func stripGGUFExt(s string) string {
	lower := strings.ToLower(s)
	if strings.HasSuffix(lower, ".gguf_file") {
		return s[:len(s)-len(".gguf_file")]
	}
	if strings.HasSuffix(lower, ".gguf") {
		return s[:len(s)-len(".gguf")]
	}
	return s
}

func parseGGUFShard(rel string) (int, int) {
	m := ggufShardRe.FindStringSubmatch(rel)
	if len(m) != 3 {
		return 0, 0
	}
	idx, err1 := strconv.Atoi(m[1])
	total, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return 0, 0
	}
	return idx, total
}

func parseAnyShard(rel string) (int, int) {
	m := anyShardRe.FindStringSubmatch(rel)
	if len(m) != 3 {
		return 0, 0
	}
	idx, err1 := strconv.Atoi(m[1])
	total, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return 0, 0
	}
	return idx, total
}

// extractQuant extracts a canonical uppercase quant token from the filename or
// parent directory segments.
func extractQuant(rel string) string {
	base := path.Base(rel)
	stem := stripGGUFExt(base)
	// Remove shard suffix like -00001-of-00004 before matching quant tokens.
	if m := ggufShardRe.FindStringSubmatchIndex(base); m != nil {
		stem = base[:m[0]]
	}

	baseQuant := findLastQuantToken(stem)

	// Check parent directories from innermost to outermost.
	var dirQuant string
	dir := path.Dir(rel)
	if dir != "." && dir != "" {
		segs := strings.Split(dir, "/")
		for i := len(segs) - 1; i >= 0; i-- {
			if q := findLastQuantToken(segs[i]); q != "" {
				dirQuant = q
				break
			}
		}
	}

	if baseQuant != "" {
		// If the parent directory carries the UD- prefix for the same quant
		// (e.g. UD-Q4_K_XL/model-Q4_K_XL.gguf), prefer the fuller UD- tag.
		if dirQuant == "UD-"+baseQuant {
			return dirQuant
		}
		return baseQuant
	}
	return dirQuant
}

func findLastQuantToken(s string) string {
	// Loop by advancing after each match start so overlapping delimiter characters
	// (like `-` between two tokens) never hide a subsequent quant token.
	var found string
	offset := 0
	for offset < len(s) {
		loc := quantTokenRe.FindStringSubmatchIndex(s[offset:])
		if loc == nil {
			break
		}
		found = strings.ToUpper(s[offset+loc[2] : offset+loc[3]])
		// Advance to the end of the captured group (not the trailing delimiter)
		// so the trailing delimiter can serve as the leading delimiter of the next token.
		offset += loc[3]
	}
	return found
}

func fallbackGGUFGroupName(base string) string {
	stem := stripGGUFExt(base)
	if m := ggufShardRe.FindStringSubmatchIndex(base); m != nil {
		stem = base[:m[0]]
	}
	stem = strings.TrimSpace(stem)
	if stem == "" {
		return "default"
	}
	return stem
}

func markRecommendedQuant(quants []QuantGroup) {
	for _, pref := range recommendedQuantOrder {
		for i := range quants {
			if strings.EqualFold(quants[i].Name, pref) {
				quants[i].Recommended = true
				return
			}
		}
	}
}

func sortShardedFiles(list []ClassifiedFile) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].ShardIndex != list[j].ShardIndex {
			return list[i].ShardIndex < list[j].ShardIndex
		}
		return list[i].Path < list[j].Path
	})
}

func classifyComponentDir(lowerDir string) (FileCategory, bool) {
	switch {
	case lowerDir == "vae",
		lowerDir == "unet",
		lowerDir == "transformer",
		lowerDir == "scheduler",
		lowerDir == "image_encoder",
		lowerDir == "feature_extractor",
		lowerDir == "safety_checker",
		strings.HasPrefix(lowerDir, "vision"),
		strings.HasPrefix(lowerDir, "controlnet"):
		return CategoryVision, true

	case strings.HasPrefix(lowerDir, "audio"),
		lowerDir == "vocoder",
		strings.HasPrefix(lowerDir, "vocoder_"),
		lowerDir == "codec",
		strings.HasPrefix(lowerDir, "codec_"):
		return CategoryAudio, true

	case strings.HasPrefix(lowerDir, "text_encoder"):
		return CategorySafetensors, true
	}
	return "", false
}

func isWeightAsset(lowerBase string) bool {
	return strings.HasSuffix(lowerBase, ".safetensors") ||
		strings.HasSuffix(lowerBase, ".onnx") ||
		strings.HasSuffix(lowerBase, ".bin")
}

func extractPrecision(lowerBase string) string {
	m := precisionRe.FindStringSubmatch(lowerBase)
	if len(m) != 2 {
		return ""
	}
	return strings.ToLower(m[1])
}

func detectFolderPrecisions(files []FileInput) map[string]int {
	sets := make(map[string]map[string]bool)
	for _, f := range files {
		rel := cleanRelPath(f.Path)
		dir, rest, hasDir := strings.Cut(rel, "/")
		if !hasDir || rest == "" {
			continue
		}
		lowerDir := strings.ToLower(dir)
		if _, ok := classifyComponentDir(lowerDir); !ok {
			continue
		}
		lowerBase := strings.ToLower(path.Base(rel))
		if !isWeightAsset(lowerBase) {
			continue
		}
		prec := extractPrecision(lowerBase)
		if prec == "" {
			prec = "full"
		}
		if sets[lowerDir] == nil {
			sets[lowerDir] = make(map[string]bool)
		}
		sets[lowerDir][prec] = true
	}
	counts := make(map[string]int, len(sets))
	for dir, set := range sets {
		counts[dir] = len(set)
	}
	return counts
}

func classifyStandaloneWeight(rel, lowerBase string) (FileCategory, string) {
	prec := extractPrecision(lowerBase)
	suffix := ""
	if prec != "" {
		suffix = ":" + prec
	}

	// Check filename prefixes for vision or audio assets at repo root or custom subdirs.
	switch {
	case strings.HasPrefix(lowerBase, "audio"),
		strings.Contains(lowerBase, "_audio"),
		strings.Contains(lowerBase, "-audio"),
		strings.HasPrefix(lowerBase, "vocoder"),
		strings.HasPrefix(lowerBase, "codec"):
		return CategoryAudio, "audio" + suffix

	case strings.HasPrefix(lowerBase, "vision"),
		strings.HasPrefix(lowerBase, "image_encoder"),
		strings.HasPrefix(lowerBase, "vae"),
		strings.HasPrefix(lowerBase, "unet"):
		return CategoryVision, "vision" + suffix
	}

	if dir := path.Dir(rel); dir != "." && dir != "" {
		top := strings.ToLower(strings.Split(dir, "/")[0])
		if top == "onnx" {
			return CategorySafetensors, "onnx" + suffix
		}
		return CategorySafetensors, top + suffix
	}

	switch {
	case strings.HasSuffix(lowerBase, ".onnx"):
		return CategorySafetensors, "onnx" + suffix
	case strings.HasSuffix(lowerBase, ".bin"):
		return CategorySafetensors, "pytorch_bin" + suffix
	default:
		return CategorySafetensors, "safetensors" + suffix
	}
}

func extractBasaltVariant(base string) string {
	stem := base
	if strings.HasSuffix(strings.ToLower(stem), ".basalt") {
		stem = stem[:len(stem)-len(".basalt")]
	}
	if q := findLastQuantToken(stem); q != "" {
		if strings.Contains(strings.ToLower(stem), "dspark") {
			return q + "-DSpark"
		}
		return q
	}
	return stem
}

func extractStrataVariant(base string) string {
	stem := base
	if strings.HasSuffix(strings.ToLower(stem), ".strata") {
		stem = stem[:len(stem)-len(".strata")]
	}
	if m := strataVariantRe.FindStringSubmatch(stem); len(m) == 2 {
		return m[1]
	}
	return stem
}

func extractDSparkVariant(rel, base string) string {
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, ".rad") || strings.HasSuffix(lower, ".rad.sha256") || strings.HasSuffix(lower, ".recipe") {
		if q := findLastQuantToken(base); q != "" {
			return "RAD-" + q
		}
		return "RAD-Bundle"
	}
	if q := extractQuant(rel); q != "" {
		return q
	}
	return stripGGUFExt(base)
}

func formatComponentLabel(key string) string {
	base, prec, hasPrec := strings.Cut(key, ":")
	if base == "basalt" && hasPrec && prec != "" {
		return prec
	}
	if base == "strata" && hasPrec && prec != "" {
		return prec
	}
	if base == "dspark" && hasPrec && prec != "" {
		return prec
	}
	var label string
	switch base {
	case "vae":
		label = "VAE"
	case "unet":
		label = "UNet"
	case "onnx":
		label = "ONNX"
	case "pytorch_bin":
		label = "PyTorch Weights"
	case "safetensors":
		label = "Safetensors Weights"
	default:
		parts := strings.Split(base, "_")
		for i, p := range parts {
			if p == "" {
				continue
			}
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
		label = strings.Join(parts, " ")
	}
	if hasPrec && prec != "" {
		return label + " (" + strings.ToUpper(prec) + ")"
	}
	return label
}

func isEssentialMetadata(rel, lowerRel, lowerBase string) bool {
	if lowerBase == "readme.md" ||
		lowerBase == "config.json" ||
		lowerBase == "configuration.json" ||
		lowerBase == "hf_quant_config.json" ||
		lowerBase == "params.json" ||
		lowerBase == "tekken.json" ||
		lowerBase == "tiktoken.model" ||
		lowerBase == "sha256sums.txt" ||
		lowerBase == "generation_config.json" ||
		lowerBase == "special_tokens_map.json" ||
		lowerBase == "added_tokens.json" ||
		lowerBase == "merges.txt" ||
		lowerBase == "preprocessor_config.json" ||
		lowerBase == "processor_config.json" ||
		lowerBase == "image_processor_config.json" ||
		lowerBase == "video_preprocessor_config.json" ||
		lowerBase == "dataset_infos.json" ||
		lowerBase == "dataset_info.json" ||
		lowerBase == "model_index.json" {
		return true
	}

	if strings.HasPrefix(lowerBase, "tokenizer") ||
		strings.HasPrefix(lowerBase, "vocab.") ||
		strings.HasPrefix(lowerBase, "chat_template") ||
		strings.HasSuffix(lowerBase, ".jinja") ||
		strings.HasPrefix(lowerBase, "license") ||
		strings.HasSuffix(lowerBase, ".index.json") {
		return true
	}

	// Tokenizer files nested under tokenizer/, tokenizer-compat/, or tokenizer_2/ directories.
	if strings.HasPrefix(lowerRel, "tokenizer/") || strings.HasPrefix(lowerRel, "tokenizer_") || strings.HasPrefix(lowerRel, "tokenizer-") {
		return true
	}

	_ = rel
	return false
}

// --- Dataset Classification ---

type datasetRule struct {
	Config  string
	Split   string
	Pattern string
}

func classifyDataset(tree *ClassifiedTree, files []FileInput, readme string) {
	rules := parseDatasetReadmeConfigs(readme)
	groupMap := make(map[string]*DatasetGroup)

	for _, f := range files {
		tree.TotalSize += f.Size
		cf := ClassifiedFile{
			Path:     f.Path,
			Size:     f.Size,
			OID:      f.OID,
			LFS:      f.LFS,
			Category: CategoryOther,
		}

		rel := cleanRelPath(f.Path)
		lowerRel := strings.ToLower(rel)
		lowerBase := strings.ToLower(path.Base(rel))

		// Essential metadata first (README.md, dataset_infos.json, LICENSE*, etc.).
		if isEssentialMetadata(rel, lowerRel, lowerBase) {
			cf.Category = CategoryMetadata
			cf.GroupKey = "metadata"
			tree.Files = append(tree.Files, cf)
			tree.MetadataFiles = append(tree.MetadataFiles, cf.Path)
			tree.MetadataSize += cf.Size
			continue
		}

		// Try matching README YAML frontmatter configs first.
		matchedConfig, matchedSplit, matched := matchDatasetRules(rel, rules)
		if !matched && isDatasetDataFile(lowerBase) {
			matchedConfig, matchedSplit = inferDatasetConfigSplit(rel)
			matched = true
		}

		if matched {
			idx, total := parseAnyShard(rel)
			cf.Category = CategoryDatasetData
			cf.GroupKey = "config:" + matchedConfig + "/split:" + matchedSplit
			cf.ShardIndex = idx
			cf.ShardTotal = total
			tree.Files = append(tree.Files, cf)

			dg, ok := groupMap[cf.GroupKey]
			if !ok {
				dg = &DatasetGroup{
					Config: matchedConfig,
					Split:  matchedSplit,
				}
				groupMap[cf.GroupKey] = dg
			}
			dg.Files = append(dg.Files, cf.Path)
			dg.TotalSize += cf.Size
			continue
		}

		tree.Files = append(tree.Files, cf)
	}

	for _, dg := range groupMap {
		sort.Strings(dg.Files)
		tree.Datasets = append(tree.Datasets, *dg)
	}
	sort.Slice(tree.Datasets, func(i, j int) bool {
		if tree.Datasets[i].Config != tree.Datasets[j].Config {
			return tree.Datasets[i].Config < tree.Datasets[j].Config
		}
		pi, pj := splitOrder(tree.Datasets[i].Split), splitOrder(tree.Datasets[j].Split)
		if pi != pj {
			return pi < pj
		}
		return tree.Datasets[i].Split < tree.Datasets[j].Split
	})

	sort.Strings(tree.MetadataFiles)
}

func splitOrder(split string) int {
	switch strings.ToLower(split) {
	case "train":
		return 0
	case "validation", "valid", "val", "dev", "eval":
		return 1
	case "test":
		return 2
	default:
		return 3
	}
}

func isDatasetDataFile(lowerBase string) bool {
	for _, ext := range datasetDataExts {
		if strings.HasSuffix(lowerBase, ext) {
			return true
		}
	}
	return false
}

// parseDatasetReadmeConfigs extracts `configs:` entries from Hugging Face
// dataset card YAML frontmatter.
func parseDatasetReadmeConfigs(readme string) []datasetRule {
	fm := extractYAMLFrontmatter(readme)
	if fm == "" {
		return nil
	}

	var doc struct {
		Configs []struct {
			ConfigName string `yaml:"config_name"`
			DataFiles  any    `yaml:"data_files"`
		} `yaml:"configs"`
	}
	if err := yaml.Unmarshal([]byte(fm), &doc); err != nil {
		return nil
	}

	var rules []datasetRule
	for _, cfg := range doc.Configs {
		cfgName := strings.TrimSpace(cfg.ConfigName)
		if cfgName == "" {
			cfgName = "default"
		}
		rules = append(rules, expandDataFiles(cfgName, cfg.DataFiles)...)
	}
	return rules
}

func extractYAMLFrontmatter(readme string) string {
	s := strings.TrimPrefix(readme, "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return ""
	}
	rest := s[4:]
	// Closing delimiter on its own line.
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "---" {
			return strings.Join(lines[:i], "\n")
		}
	}
	return ""
}

func expandDataFiles(cfgName string, raw any) []datasetRule {
	var out []datasetRule
	switch v := raw.(type) {
	case string:
		if p := cleanRelPath(v); p != "" {
			out = append(out, datasetRule{Config: cfgName, Split: "train", Pattern: p})
		}
	case []any:
		for _, item := range v {
			switch entry := item.(type) {
			case string:
				if p := cleanRelPath(entry); p != "" {
					out = append(out, datasetRule{Config: cfgName, Split: "train", Pattern: p})
				}
			case map[string]any:
				split := "train"
				if s, ok := entry["split"].(string); ok && strings.TrimSpace(s) != "" {
					split = strings.TrimSpace(s)
				}
				for _, pat := range extractStringSlice(entry["path"]) {
					if p := cleanRelPath(pat); p != "" {
						out = append(out, datasetRule{Config: cfgName, Split: split, Pattern: p})
					}
				}
			}
		}
	case map[string]any:
		// Sort keys for deterministic rule evaluation order.
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, split := range keys {
			for _, pat := range extractStringSlice(v[split]) {
				if p := cleanRelPath(pat); p != "" {
					out = append(out, datasetRule{Config: cfgName, Split: split, Pattern: p})
				}
			}
		}
	}
	return out
}

func extractStringSlice(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		res := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				res = append(res, s)
			}
		}
		return res
	}
	return nil
}

func matchDatasetRules(rel string, rules []datasetRule) (string, string, bool) {
	for _, r := range rules {
		if MatchGlob(r.Pattern, rel) {
			return r.Config, r.Split, true
		}
	}
	return "", "", false
}

func inferDatasetConfigSplit(rel string) (string, string) {
	parts := strings.Split(rel, "/")
	base := parts[len(parts)-1]
	split := inferSplitFromFilename(base)

	switch len(parts) {
	case 1:
		// Root file: train-00000-of-00002.parquet
		if split == "" {
			split = "train"
		}
		return "default", split

	case 2:
		// One folder: data/train-00000-of-00002.parquet OR <config>/train.parquet
		dir := parts[0]
		lowerDir := strings.ToLower(dir)
		if lowerDir == "data" {
			if split == "" {
				split = "train"
			}
			return "default", split
		}
		if knownDatasetSplits[lowerDir] {
			return "default", lowerDir
		}
		if split == "" {
			split = "train"
		}
		return dir, split

	default:
		// Nested folders:
		// - data/<config>/<split>-00000.parquet
		// - <config>/<split>/part-0000.parquet
		// - data/<split>/part-0000.parquet
		first := parts[0]
		second := parts[1]
		if strings.ToLower(first) == "data" {
			if knownDatasetSplits[strings.ToLower(second)] {
				return "default", strings.ToLower(second)
			}
			if split == "" && len(parts) >= 4 && knownDatasetSplits[strings.ToLower(parts[2])] {
				split = strings.ToLower(parts[2])
			}
			if split == "" {
				split = "train"
			}
			return second, split
		}
		if knownDatasetSplits[strings.ToLower(second)] {
			return first, strings.ToLower(second)
		}
		if split == "" {
			split = "train"
		}
		return first, split
	}
}

func inferSplitFromFilename(base string) string {
	lower := strings.ToLower(base)
	// Strip known dataset extensions.
	stem := lower
	for _, ext := range datasetDataExts {
		if strings.HasSuffix(stem, ext) {
			stem = stem[:len(stem)-len(ext)]
			break
		}
	}
	if knownDatasetSplits[stem] {
		return stem
	}
	// Check prefix before '-' or '_' or '.'.
	for _, sep := range []string{"-", "_", "."} {
		if prefix, _, ok := strings.Cut(stem, sep); ok && knownDatasetSplits[prefix] {
			return prefix
		}
	}
	return ""
}

// --- Selection Resolution ---

// ResolveSelection evaluates a SelectionSpec against a ClassifiedTree using the
// precedence:
//
//	(semantic groups + IncludeMeta) UNION IncludeGlobs UNION ExplicitAdd
//	MINUS ExcludeGlobs MINUS ExplicitRemove.
func (c *DefaultClassifier) ResolveSelection(tree ClassifiedTree, spec SelectionSpec) SelectionResult {
	fileByPath := make(map[string]ClassifiedFile, len(tree.Files))
	for _, f := range tree.Files {
		fileByPath[f.Path] = f
	}

	selected := make(map[string]bool)

	if spec.AllFiles {
		for _, f := range tree.Files {
			selected[f.Path] = true
		}
	} else {
		// 1. GGUF Quants
		if len(spec.Quants) > 0 {
			want := toSet(spec.Quants)
			for _, qg := range tree.Quants {
				if want["*"] || want[qg.Name] {
					for _, p := range qg.Files {
						selected[p] = true
					}
				}
			}
		}

		// 2. Engram Quants
		if len(spec.EngramQuants) > 0 {
			want := toSet(spec.EngramQuants)
			for _, eg := range tree.Engrams {
				if want["*"] || want[eg.Name] || want["engram:"+eg.Name] {
					for _, p := range eg.Files {
						selected[p] = true
					}
				}
			}
		}

		// 3. MMProj files
		if len(spec.MMProjFiles) > 0 {
			want := toSet(spec.MMProjFiles)
			for _, mp := range tree.MMProjs {
				if want["*"] || want[mp.Path] || want[mp.Name] {
					selected[mp.Path] = true
				}
			}
		}

		// 4. Vision / Audio / Safetensors Components
		if len(spec.Components) > 0 {
			want := toSet(spec.Components)
			for _, cg := range tree.Components {
				if want["*"] || want[cg.Key] {
					for _, p := range cg.Files {
						selected[p] = true
					}
				}
			}
		}

		// 5. Dataset Configs & Splits
		if len(spec.DatasetConfigs) > 0 || len(spec.DatasetSplits) > 0 {
			wantCfg := toSet(spec.DatasetConfigs)
			wantSplit := toSet(spec.DatasetSplits)
			for _, dg := range tree.Datasets {
				cfgOK := len(wantCfg) == 0 || wantCfg["*"] || wantCfg[dg.Config]
				splitKey := dg.Config + "/" + dg.Split
				groupKey := "config:" + dg.Config + "/split:" + dg.Split
				splitOK := len(wantSplit) == 0 || wantSplit["*"] || wantSplit[dg.Split] || wantSplit[splitKey] || wantSplit[groupKey]
				if cfgOK && splitOK {
					for _, p := range dg.Files {
						selected[p] = true
					}
				}
			}
		}

		// 6. Essential Metadata
		if spec.IncludeMeta {
			for _, p := range tree.MetadataFiles {
				selected[p] = true
			}
		}
	}

	// UNION IncludeGlobs
	for _, glob := range spec.IncludeGlobs {
		if glob == "" {
			continue
		}
		for _, f := range tree.Files {
			if MatchGlob(glob, f.Path) {
				selected[f.Path] = true
			}
		}
	}

	// UNION ExplicitAdd
	for _, p := range spec.ExplicitAdd {
		if _, exists := fileByPath[p]; exists {
			selected[p] = true
		}
	}

	// MINUS ExcludeGlobs
	for _, glob := range spec.ExcludeGlobs {
		if glob == "" {
			continue
		}
		for p := range selected {
			if MatchGlob(glob, p) {
				delete(selected, p)
			}
		}
	}

	// MINUS ExplicitRemove
	for _, p := range spec.ExplicitRemove {
		delete(selected, p)
	}

	paths := make([]string, 0, len(selected))
	var totalSize int64
	for p := range selected {
		paths = append(paths, p)
		totalSize += fileByPath[p].Size
	}
	sort.Strings(paths)

	return SelectionResult{
		SelectedPaths: paths,
		SelectedSet:   selected,
		TotalSize:     totalSize,
		FileCount:     len(paths),
	}
}

func toSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, item := range items {
		m[item] = true
	}
	return m
}

func cleanRelPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	p = strings.TrimPrefix(p, "/")
	return p
}

// MatchGlob performs case-sensitive glob matching against a slash-separated
// file path. It supports:
//   - `*`  matching any sequence of non-`/` characters
//   - `**` matching any sequence of characters including `/` (with `**/` able
//     to match zero or more directory segments)
//   - `?`  matching any single non-`/` character
func MatchGlob(pattern, target string) bool {
	pRunes := []rune(pattern)
	tRunes := []rune(target)
	pLen := len(pRunes)
	tLen := len(tRunes)

	// Memoization table: 0 = unvisited, 1 = false, 2 = true.
	memo := make([]uint8, (pLen+1)*(tLen+1))

	var match func(pi, ti int) bool
	match = func(pi, ti int) bool {
		idx := pi*(tLen+1) + ti
		if memo[idx] != 0 {
			return memo[idx] == 2
		}

		res := false
		switch {
		case pi == pLen && ti == tLen:
			res = true

		case pi == pLen:
			res = false

		// Directory-level "**/" at start of pattern or immediately after '/'.
		case pi+2 < pLen && pRunes[pi] == '*' && pRunes[pi+1] == '*' && pRunes[pi+2] == '/' &&
			(pi == 0 || pRunes[pi-1] == '/'):
			// Option 1: match zero directory segments (skip "**/").
			if match(pi+3, ti) {
				res = true
			} else {
				// Option 2: consume one whole directory segment ending in '/'.
				for k := ti; k < tLen; k++ {
					if tRunes[k] == '/' {
						if match(pi, k+1) {
							res = true
						}
						break
					}
				}
			}

		// General "**" matches zero or more of any rune (including '/').
		case pi+1 < pLen && pRunes[pi] == '*' && pRunes[pi+1] == '*':
			if match(pi+2, ti) {
				res = true
			} else if ti < tLen && match(pi, ti+1) {
				res = true
			}

		// Single "*" matches zero or more non-'/' runes.
		case pRunes[pi] == '*':
			if match(pi+1, ti) {
				res = true
			} else if ti < tLen && tRunes[ti] != '/' && match(pi, ti+1) {
				res = true
			}

		// "?" matches exactly one non-'/' rune.
		case pRunes[pi] == '?':
			if ti < tLen && tRunes[ti] != '/' {
				res = match(pi+1, ti+1)
			}

		// Literal case-sensitive rune match.
		default:
			if ti < tLen && pRunes[pi] == tRunes[ti] {
				res = match(pi+1, ti+1)
			}
		}

		if res {
			memo[idx] = 2
		} else {
			memo[idx] = 1
		}
		return res
	}

	return match(0, 0)
}
