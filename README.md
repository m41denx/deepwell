# DeepWell

**A self-hosted Hugging Face mirror and registry for GGUF models (including split shards, engram/PLE tables, multimodal assets), Strata bundles, Basalt NVFP4/MXFP8 packs, DSpark speculators, and datasets.**

DeepWell keeps archival, takedown-proof copies of Hugging Face repositories on your own Local FS or S3 storage and serves them over a Hugging Face Hub-compatible HTTP API (`HF_ENDPOINT`) — ready for air-gapped networks, `vLLM`, `llama-server`, Unsloth Studio, `huggingface_hub`, and `datasets`.

![DeepWell Web UI](.github/assets/screenshot.png)

## Features

- **Explore & Selective Mirroring:** Search Hugging Face directly inside the Web UI, preview classified **GGUF quantizations** (multi-shard sets grouped automatically), **Engram / PLE files** (`engram/*-engram-<Quant>.gguf_file`), **mmproj** vision projectors, image/audio model components, and dataset configs/splits — plus an **Advanced** file tree & include/exclude glob editor with live size calculation.
- **Takedown & Soft-Takedown Protection:** Scheduled refreshes never delete local weights if upstream returns `404`/`451` (`upstream_gone`). If a new upstream commit drops previously mirrored selected files, DeepWell holds `main` at the last known-good snapshot (`soft_takedown_review`) until you explicitly approve advancing.
- **Harbor-Style Streaming Pull-Through:** Optional allowlisted pull-through proxy over plain resumable HTTPS (no Xet). Uncached files stream immediately to the client via spool-and-tail coalescing while persisting SHA-256-verified blobs to storage in parallel.
- **Pluggable Storage & Zero-CGO SQLite:** Metadata lives in SQLite (GORM, WAL mode); blobs live in content-addressed **Local FS** or **S3-compatible** storage with cross-snapshot deduplication and manual Blob GC.
- **Encrypted Secrets & Scoped Tokens:** First-account-is-admin bootstrap, AES-256-GCM encrypted origin-bound upstream HF tokens, and scoped `dw_` client tokens.

## Quickstart

### Docker Compose

```bash
docker compose up -d
```

To update to the latest published image: `docker compose pull && docker compose up -d`.

Open `http://localhost:8080`, create your administrator account on `/setup`, and start exploring Hugging Face.

### From Source

Requires Go 1.26+ and [Bun](https://bun.sh) 1.x.

```bash
make build
./deepwell
```

## Using DeepWell with Clients

Point any Hugging Face-compatible client at DeepWell via `HF_ENDPOINT`:

```bash
export HF_ENDPOINT="http://localhost:8080"
# Optional if anonymous HF reads are disabled:
export HF_TOKEN="dw_..."

# huggingface_hub / transformers / datasets
hf download unsloth/Qwen3-32B-GGUF --include "*Q4_K_XL*"

# vLLM
vllm serve unsloth/Qwen3-32B-GGUF

# llama-server with Engram / PLE table
llama-server -m Qwen3-UD-Q4_K_XL-00001-of-00004.gguf \
  --ple engram/Qwen3-engram-Q8_0.gguf_file
```

Every mirrored repository page also includes a **Use This Model** panel with copyable commands pre-filled with your DeepWell URL and exact mirrored GGUF / `--ple` / `--mmproj` paths.

## Configuration

DeepWell reads optional `deepwell.yaml` (`-config /path/to/deepwell.yaml`) and `DEEPWELL_*` environment variables:

| Variable | Default | Description |
|---|---|---|
| `DEEPWELL_LISTEN_ADDR` | `:8080` | HTTP listen address |
| `DEEPWELL_PUBLIC_URL` | *(auto)* | External base URL shown in UI snippets |
| `DEEPWELL_DATA_DIR` | `./data` | Directory for SQLite DB, staging, master key, and local blobs |
| `DEEPWELL_STORAGE_TYPE` | `local` | Blob storage backend: `local` or `s3` |
| `DEEPWELL_S3_ENDPOINT` | | S3 / MinIO endpoint (`host:port`) |
| `DEEPWELL_S3_BUCKET` | | S3 bucket name |
| `DEEPWELL_S3_REGION` | `us-east-1` | S3 region |
| `DEEPWELL_S3_ACCESS_KEY` | | S3 access key |
| `DEEPWELL_S3_SECRET_KEY` | | S3 secret key |
| `DEEPWELL_S3_USE_SSL` | `true` | Use TLS for S3 connections |
| `DEEPWELL_ENCRYPTION_KEY` | *(auto)* | 32-byte hex/base64 key (auto-generated in `<data_dir>/master.key` if unset) |
| `DEEPWELL_ADMIN_USER` | | Optional headless admin username bootstrap |
| `DEEPWELL_ADMIN_PASSWORD` | | Optional headless admin password bootstrap |

## License

MIT — see [LICENSE](LICENSE).
