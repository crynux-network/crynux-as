# VRAM tiers and mainstream models

Use this guide after reading the model-selection rules in `crynux://guides/raw-task`. Prefer a matching `list_models` row with `on_disk_node_count >= 1`, then set create `min_vram` to that row's `min_vram` (or a higher floor if you intentionally restrict hardware).

The models below are coverage samples. They are not an allowlist. Peak VRAM still depends on resolution, frame count, context length, and KV cache. When a catalog row exists, copy that row's `dtype` / `quantization_config` / `components` instead of inventing a mix.

`min_vram` is the hardware floor for matching. A node matches when its reported GPU VRAM in GB is greater than or equal to create `min_vram`. A 96 GB-class node can run a `min_vram=24` task; a 24 GB node cannot run `min_vram=80`.

Some NVIDIA GPUs report less total VRAM than the marketed size when ECC is enabled: ECC parity bits are stored in GDDR, so the driver-reported total shrinks (CUDA documents about 6.25% for GDDR with ECC). The driver may also reserve a small amount of memory for internal use. A marketed 96 GB card often reports about 95 GB. When you intend to target that card class, set create `min_vram` to the reported value or lower (for example `95`), not the marketed `96`.

TaskArgs JSON for every model below lives in the type-specific guides:

- Chat: `crynux://guides/task-args/llm`
- Image: `crynux://guides/task-args/image`
- Video: `crynux://guides/task-args/video`

## Chat

`list_models` catalog `chat`. One primary model per tier.

| Tier | Typical cards | Model |
|------|---------------|-------|
| 24 GB | RTX 4090 class | `Qwen/Qwen3.5-9B` bf16 (no quant) |
| 32 GB | RTX 5090 class | `Qwen/Qwen3.8-27B` BitsAndBytes NF4 |
| 80 GB | A100 80GB class | `Qwen/Qwen3.8-27B` bf16 (no quant) |
| 96 GB | Pro 6000 class | `Qwen/Qwen3.8-27B` bf16 (no quant; `min_vram=95`) |

## Image

`list_models` catalog `image`. One primary model per tier.

| Tier | Typical cards | Model |
|------|---------------|-------|
| 24 GB | RTX 4090 class | `Qwen/Qwen-Image-2.1-Turbo` base; replace `transformer` with a community GGUF Q4 file via `components` (for example `chilozk1022/Qwen-Image-2.1-Turbo-Quantized`); BitsAndBytes NF4 on `text_encoder` |
| 32 GB | RTX 5090 class | `Qwen/Qwen-Image-2.1` BitsAndBytes NF4 |
| 80 GB | A100 80GB class | `black-forest-labs/FLUX.2-klein-4B` bf16 (no quant) |
| 96 GB | Pro 6000 class | `Qwen/Qwen-Image-2.1` bf16 (no quant) |

## Video

`list_models` catalog `video`. Input mode is selected by media fields: T2V = prompt only; I2V = prompt + `image`; FLF2V = prompt + `image` + `last_image`; R2V = prompt + `references`.

| Tier | T2V | I2V | FLF2V | R2V |
|------|-----|-----|-------|-----|
| 24 GB | `Wan2.2-TI2V-5B` BitsAndBytes NF4 | Same TI2V-5B + `image`, BitsAndBytes NF4 | `Wan2.1-FLF2V-14B-720P` BitsAndBytes NF4 | |
| 32 GB | `Wan2.2-T2V-A14B` BitsAndBytes NF4 | `Wan2.2-I2V-A14B` BitsAndBytes NF4 | `Wan2.2-I2V-A14B` BitsAndBytes NF4 + both frames (or keep Wan2.1 FLF2V NF4) | |
| 80 GB | Same A14B BitsAndBytes NF4 as 32 GB | Same I2V-A14B BitsAndBytes NF4 as 32 GB | Same I2V-A14B BitsAndBytes NF4 FLF as 32 GB | |
| 96 GB | `Wan2.2-T2V-A14B` bf16 (no quant) | `Wan2.2-I2V-A14B` bf16 (no quant) | `Wan2.2-I2V-A14B` bf16 (no quant) + both frames | |

Checkpoint names in full:

- T2V 5B: `Wan-AI/Wan2.2-TI2V-5B-Diffusers`
- T2V A14B: `Wan-AI/Wan2.2-T2V-A14B-Diffusers`
- I2V / FLF A14B: `Wan-AI/Wan2.2-I2V-A14B-Diffusers`
- FLF 24 GB: `Wan-AI/Wan2.1-FLF2V-14B-720P-Diffusers`
- With audio (T2V / I2V / FLF2V / R2V): `MiniMaxAI/MiniMax-H3` BitsAndBytes NF4 on `transformer` (or `transformer_ref` for R2V) and `text_encoder`. Create `min_vram` MUST be greater than `70` (use `71`). Resident NF4 weights are about 43 GB, so 80 GB and 96 GB class cards both match; H3 does not require a 96 GB floor.

## How to apply this with MCP tools

1. Call `list_models` (`catalog` `chat`, `image`, or `video`).
2. Prefer a row whose model and quant match a tier above and `on_disk_node_count >= 1`.
3. Copy that entire row into TaskArgs using the matching task-args guide for the JSON shape; set create `min_vram` from the row or from the matching VRAM tier above.
4. For video, pick the checkpoint for the needed mode from the Video section, then set media fields for that mode.
