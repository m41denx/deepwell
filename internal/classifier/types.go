package classifier

// RepoKind represents the kind of Hugging Face repository ("model" or "dataset").
type RepoKind = string

// Supported repository kinds.
const (
	RepoKindModel   RepoKind = "model"
	RepoKindDataset RepoKind = "dataset"
)

// FileCategory describes the semantic role of a file within a repository tree.
type FileCategory string

// Semantic file categories produced by FileClassifier.
const (
	CategoryGGUFWeight  FileCategory = "gguf_weight"
	CategoryGGUFEngram  FileCategory = "gguf_engram"
	CategoryMMProj      FileCategory = "mmproj"
	CategoryStrata      FileCategory = "strata"
	CategoryBasalt      FileCategory = "basalt"
	CategoryDSpark      FileCategory = "dspark"
	CategoryVision      FileCategory = "vision"
	CategoryAudio       FileCategory = "audio"
	CategorySafetensors FileCategory = "safetensors"
	CategoryDatasetData FileCategory = "dataset_data"
	CategoryMetadata    FileCategory = "metadata"
	CategoryOther       FileCategory = "other"
)

// FileInput is a self-contained representation of a repository file entry
// passed to the classifier.
type FileInput struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	OID  string `json:"oid"`
	LFS  bool   `json:"lfs"`
}

// ClassifiedFile is a repository file annotated with its semantic category,
// group key, optional quantization tag, and shard metadata.
type ClassifiedFile struct {
	Path       string       `json:"path"`
	Size       int64        `json:"size"`
	OID        string       `json:"oid,omitempty"`
	LFS        bool         `json:"lfs"`
	Category   FileCategory `json:"category"`
	GroupKey   string       `json:"group_key,omitempty"`
	Quant      string       `json:"quant,omitempty"`
	ShardIndex int          `json:"shard_index,omitempty"`
	ShardTotal int          `json:"shard_total,omitempty"`
}

// QuantGroup collapses single-file or multi-shard GGUF weight files of the same
// quantization into a single selectable group.
type QuantGroup struct {
	Name        string   `json:"name"`
	Files       []string `json:"files"`
	TotalSize   int64    `json:"total_size"`
	ShardCount  int      `json:"shard_count"`
	Recommended bool     `json:"recommended"`
}

// EngramGroup collapses GGUF engram/PLE table files sharing the same quant tag.
type EngramGroup struct {
	Name      string   `json:"name"`
	Files     []string `json:"files"`
	TotalSize int64    `json:"total_size"`
}

// MMProjGroup describes a selectable multimodal projector GGUF file.
type MMProjGroup struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ComponentGroup groups non-GGUF model assets (vision, audio, safetensors, etc.)
// by component key.
type ComponentGroup struct {
	Key       string       `json:"key"`
	Label     string       `json:"label"`
	Category  FileCategory `json:"category"`
	Files     []string     `json:"files"`
	TotalSize int64        `json:"total_size"`
}

// DatasetGroup groups dataset shard files by config and split.
type DatasetGroup struct {
	Config    string   `json:"config"`
	Split     string   `json:"split"`
	Files     []string `json:"files"`
	TotalSize int64    `json:"total_size"`
}

// ClassifiedTree is the complete structured classification result for a repo.
type ClassifiedTree struct {
	Kind          string           `json:"kind"`
	Files         []ClassifiedFile `json:"files"`
	Quants        []QuantGroup     `json:"quants"`
	Engrams       []EngramGroup    `json:"engrams"`
	MMProjs       []MMProjGroup    `json:"mmprojs"`
	Components    []ComponentGroup `json:"components"`
	Datasets      []DatasetGroup   `json:"datasets"`
	MetadataFiles []string         `json:"metadata_files"`
	MetadataSize  int64            `json:"metadata_size"`
	TotalSize     int64            `json:"total_size"`
}

// SelectionSpec captures a semantic + glob + explicit file selection rule set
// persisted on a mirrored repository.
type SelectionSpec struct {
	AllFiles       bool     `json:"all_files"`
	Quants         []string `json:"quants,omitempty"`
	EngramQuants   []string `json:"engram_quants,omitempty"`
	MMProjFiles    []string `json:"mmproj_files,omitempty"`
	Components     []string `json:"components,omitempty"`
	DatasetConfigs []string `json:"dataset_configs,omitempty"`
	DatasetSplits  []string `json:"dataset_splits,omitempty"`
	IncludeMeta    bool     `json:"include_meta"`
	IncludeGlobs   []string `json:"include_globs,omitempty"`
	ExcludeGlobs   []string `json:"exclude_globs,omitempty"`
	ExplicitAdd    []string `json:"explicit_add,omitempty"`
	ExplicitRemove []string `json:"explicit_remove,omitempty"`
}

// SelectionResult is the concrete list and size summary of selected files.
type SelectionResult struct {
	SelectedPaths []string        `json:"selected_paths"`
	SelectedSet   map[string]bool `json:"selected_set"`
	TotalSize     int64           `json:"total_size"`
	FileCount     int             `json:"file_count"`
}

// FileClassifier analyzes a repository tree into structured selectable groups
// and resolves a SelectionSpec into concrete file paths.
type FileClassifier interface {
	Classify(kind string, files []FileInput, readme string) ClassifiedTree
	ResolveSelection(tree ClassifiedTree, spec SelectionSpec) SelectionResult
}
