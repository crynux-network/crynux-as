# Video TaskArgs

Schema (main): https://github.com/crynux-network/stable-diffusion-task/blob/main/schema/video-task.json

`task_type` for create tools is `3`. Select a row whose `generation_modes` includes the intended input mode. Rows with the same ID can support different modes. An empty array means unspecified support and does not block API submissions. Never send this list as a TaskArgs field. Prefer copying `dtype`, `quantization_config`, `components`, and `loras` from one `list_models` video row together with `base_model.name`.

## Fields

| Field | Notes |
|-------|--------|
| `version` | Required TaskArgs version string. |
| `base_model` | `{ "name", "revision"? }` (required). |
| `dtype` | On Crynux AS Raw create: must be concrete `float16`, `bfloat16`, or `float32`. Prefer the catalog row. |
| `prompt` | Optional string. At least one of a non-empty `prompt` or conditioning media is required. |
| `negative_prompt` | Optional string or `null`. |
| `image` / `last_image` | Optional data URLs. `image` alone → image-to-video; `image` + `last_image` → first-last-frame. |
| `keyframes` | Optional array of `{ image, frame_index, strength? }`. Must not be combined with `image` / `last_image`. |
| `references` | Optional array of `{ type: "image"\|"video"\|"audio", data }`. Must not be only audio without visual conditioning. |
| `video` / `mask_video` / `audio` | Optional data URLs. `mask_video` requires `video` or `animate`. `audio` requires `image` or `references`. |
| `strength` | Optional number in `[0, 1]`. |
| `conditioning_scale` | Optional number in `[0, 2]`. |
| `animate` | Optional object. Nested fields below. |
| `task_config` | Object (schema default empty object). Nested fields below. |
| `pipeline_args` | Optional object for additional model settings. See the reserved keys below. |
| `loras` | Optional list. Nested fields below. Prefer the catalog row. |
| `components` | Optional map. Nested fields below. Prefer the catalog row. Changes the required model file set. |
| `quantization_config` | Optional object or `null`. Nested fields below. Prefer the catalog row. Crynux AS accepts only `quant_method` `bitsandbytes` here; GGUF uses `components`. |

Input mode is derived from which media fields you set: `t2v`, `i2v`, `flf2v`, `keyframes`, `r2v`, `v2v`, `animate`, or `a2v`.

Wan 2.1 / 2.2 checkpoints produce a video-only `mp4` (no generated soundtrack). `MiniMaxAI/MiniMax-H3` covers T2V / I2V / FLF2V / R2V (`references`) and always generates a soundtrack with the video; create `min_vram` MUST be greater than `70` (use `71`). Checkpoint and quant by VRAM tier are in `crynux://guides/vram-models`.

### `task_config`

| Field | Handling |
|-------|----------|
| `width` | Optional positive integer, maximum `4096`. For Crynux AS fee: when omitted, AS uses the decoded width of the first conditioning image (`image`, then `last_image`, then `keyframes[0].image`, then the first `references` entry with `type` `image`); with no conditioning image, AS uses `832`. A conditioning image used for dimensions must be a base64 image data URL. |
| `height` | Optional positive integer, maximum `4096`. Same AS fill order as `width`; default without an image is `480`. |
| `num_frames` | Optional positive integer, maximum `1025`. Schema / AS fee default when omitted: `81`. `0` fails create. |
| `fps` | Optional number in `(0, 120]`. Defaults to the model’s default frame rate. Does not affect the AS fee. |
| `steps` | Optional positive integer, maximum `100`. Schema / AS fee default when omitted: `30`. `0` fails create. |
| `seed` | Integer in `[0, 2147483647]`. Optional: when omitted, AS writes a random value in that range before persist. When present (including `0`), AS keeps it unchanged. |
| `guidance_scale` | Optional number `>= 0` or `null`. Omit or use `null` for the model default. For models with a second guidance setting, use `pipeline_args.guidance_scale_2`. Does not affect the AS fee. |

AS fee units: `width * height * num_frames * steps`.

### `animate`

| Field | Handling |
|-------|----------|
| `mode` | `"animate"` (default) or `"replace"`. |
| `pose_video` | Optional data URL. |
| `face_video` | Optional data URL. |
| `background_video` | Required when `mode` is `"replace"`. |
| `prev_segment_conditioning_frames` | Optional integer in `(0, 16]`. |

When `mode` is `"replace"`, `mask_video` is also required on the top-level TaskArgs.

### `pipeline_args`

Use this optional object for extra settings supported by the selected model, such as `guidance_scale_2`. Keep the standard fields above in their documented locations. Reserved keys include `prompt`, `negative_prompt`, `image`, `last_image`, `video`, `mask_video`, `width`, `height`, `num_frames`, `fps`, `num_inference_steps`, `guidance_scale`, `true_cfg_scale`, `strength`, `conditioning_scale` and `generator`.

### `loras`

Omit the field or use `[]` for no LoRA. Otherwise a list of objects:

| Field | Handling |
|-------|----------|
| `model` | Required. HuggingFace LoRA repository id (normalized to lowercase by AS). |
| `revision` | Optional string or `null`. |
| `weight_file_name` | Optional string. Default `""`. |
| `weight` | Optional integer in `(0, 100]`. Default `100`. |
| `target` | Optional. One of `auto` (default), `transformer`, `transformer_2`, `transformer_ref`, `both`. Routes the adapter onto MoE / dual-transformer checkpoints. |

LoRA entries are **not** part of the required model file set and do **not** cause `model_not_ready`. They are part of the run-config identity.

### `components`

Use `{}` to keep the base model’s weights. To replace a component, map its name to a source object. Use the names from the selected `list_models` row or the base repository’s `model_index.json` or `modular_model_index.json`.

| Field | Handling |
|-------|----------|
| `format` | Required non-empty string. Current adapters: `gguf`, `diffusers`. |
| `repo` | Required. HuggingFace repository for the replacement. |
| `revision` | Optional string, or `null`. |
| `format_kwargs` | Optional object (default `{}`). Keys depend on `format`. |

**`format: "gguf"`**

| `format_kwargs` key | Handling |
|---------------------|----------|
| `filename` | Required. Exact GGUF file name inside `repo`. |

For GGUF, set `components` using the model’s supported names, such as `transformer`, `transformer_2` or `transformer_ref`. Omit `quantization_config` or set it to `null` unless you also want BitsAndBytes for a different, unquantized component. Use only one quantization method per component.

**`format: "diffusers"`**

| `format_kwargs` key | Handling |
|---------------------|----------|
| `subfolder` | Optional. Non-empty subdirectory inside `repo`. Do not set `filename`. |

`components` participates in the required model file set: a different `repo` / `format` / relevant `format_kwargs` can change on-disk readiness and can cause `model_not_ready`.

### `quantization_config`

Use `quantization_config` to quantize selected model components for this task.

| Value | Handling |
|-------|----------|
| omit | With an explicit dtype, keep the supplied weights. Otherwise AS can fill quantization and missing components from one matching row that does not exclude the requested mode. |
| `null` | Keep the supplied weights as they are. Use this for floating-point models, GGUF-only configurations and models already quantized by the publisher. |
| object | Crynux AS requires `quant_method` = `bitsandbytes` for Video tasks. Any other method (including `gguf` here) fails create with HTTP 400. |

Object fields (all required when the object is present):

| Field | Handling |
|-------|----------|
| `quant_method` | Must be `"bitsandbytes"` on Crynux AS Video create. |
| `components_to_quantize` | Non-empty array of unique component names supported by the selected model. Coverage includes `transformer`, pairs such as `transformer` + `text_encoder`, and dual-expert sets such as `transformer` + `transformer_2` when those names exist. One config applies the same `quant_kwargs` to every listed name. |
| `quant_kwargs` | Object. Only the keys below are allowed; unknown keys fail AS create. Must set **exactly one** of `load_in_4bit: true` or `load_in_8bit: true`. |

#### BitsAndBytes 4-bit (`load_in_4bit: true`)

| `quant_kwargs` key | Handling |
|--------------------|----------|
| `load_in_4bit` | `true` (required for this mode). |
| `load_in_8bit` | Must be absent or `false`. |
| `bnb_4bit_quant_type` | Optional. Allowed: `nf4`, `fp4`. |
| `bnb_4bit_compute_dtype` | Optional. Allowed: `float16`, `bfloat16`, `float32`. When omitted, the task's `dtype` applies. |
| `bnb_4bit_use_double_quant` | Optional boolean. |
| `bnb_4bit_quant_storage` | Optional. Allowed: `float16`, `bfloat16`, `float32`, `float64`, `int8`, `uint8`. |
| `llm_int8_*` | If present, still subject to the shared key allowlist / false-only rules below. |

#### BitsAndBytes INT8 (`load_in_8bit: true`)

| `quant_kwargs` key | Handling |
|--------------------|----------|
| `load_in_8bit` | `true` (required for this mode). |
| `load_in_4bit` | Must be absent or `false`. |
| `llm_int8_threshold` | Optional. JSON number whose literal has a fractional part or exponent (write `6.0`, not `6`). |
| `llm_int8_skip_modules` | Optional. `null` or an array of strings. |
| `llm_int8_enable_fp32_cpu_offload` | Optional; must be `false` if present. |
| `llm_int8_has_fp16_weight` | Optional; must be `false` if present. |

`quantization_config` does **not** change the required download file set by itself. It does change run-config identity. Prefer copying the full `list_models` row.

## Model-specific requirements

Find the selected `base_model.name` and the inputs you want to use. The last two columns give example `task_config` values for a clip of about five seconds.

| `base_model.name` | Inputs | `num_frames` | `fps` |
|---|---|---:|---:|
| `MiniMaxAI/MiniMax-H3` | Text alone, `image`, `image` + `last_image`, or `references` | 124 | 24 |
| `Wan-AI/Wan2.2-TI2V-5B-Diffusers` | Text with optional `image` | 121 | 24 |
| `Wan-AI/Wan2.2-T2V-A14B-Diffusers` | Text only | 81 | 16 |
| `Wan-AI/Wan2.2-I2V-A14B-Diffusers` | `image` with optional `last_image` | 81 | 16 |
| `Wan-AI/Wan2.1-FLF2V-14B-720P-Diffusers` | `image` + `last_image` | 81 | 16 |

### Frame count and playback time

Playback time in seconds is approximately `num_frames / fps`. Choose a supported frame count for the requested length. The task can fail if the model rounds the count to a different value.

| Model | Frame count (`n` is a nonnegative integer) | Examples |
|---|---|---|
| MiniMax-H3 and Pika H3 Flex | `num_frames % 17 == 5` and 5–15 seconds at native 24 FPS | 124, 141, 158, 175, 192, 209, 226, 243, 260, 277, 294, 311, 328, 345 |
| Wan models listed above, standard CogVideoX and HunyuanVideo | `4n + 1` | 49, 81, 121 |
| Mochi | `6n + 1` | 19, 49, 85 |
| LTX and LTX2 | `8n + 1` | 49, 81, 97, 121 |

MiniMax-H3 requires an explicit frame count because the default of 81 is too short. At 24 FPS, 120 frames give exactly five seconds but violate the frame-count rule. Use 124 frames for about 5.17 seconds. Changing `fps` does not change the 5–15 second check at 24 FPS. For the listed Wan models, 81 frames at 16 FPS gives about 5.06 seconds and 121 at 24 FPS gives about 5.04 seconds.

These counts assume the standard model configuration. For custom variants, Echo and PAN 2, use the frame counts documented for the selected model. For Wan or CogVideoX video-to-video tasks, match the source clip’s frame count. On Sana Video and Latte, `num_frames` alone does not control output length.

### Resolution

When you set `width` and `height`, each must be a multiple of the indicated value and match the final video. Individual model versions can require a larger multiple.

| Multiple | Model examples |
|---|---|
| 8 | Allegro, AnimateDiff (including PAG and ControlNet), CogVideoX, ConsisID, Latte, Mochi, Stable Video Diffusion |
| 16 | AnyFlow / FAR, ChronoEdit, Cosmos Text/Video-to-World, Cosmos2 Video-to-World, Cosmos 2.5 Predict / Transfer, EasyAnimate, Helios / Pyramid, HunyuanVideo including Framepack and Skyreels I2V, Kandinsky 5 T2V / I2V, LucyEdit, SkyReels V2, classic Wan T2V / I2V / V2V / Animate |
| 32 | Released MiniMax-H3 and Pika H3 Flex, classic LTX / LTX2 generation and conditioning, Sana Video T2V / I2V |
| Varies by model version | Wan VACE, PAN 2, Motif Video, Echo, Cosmos 3 and Kandinsky 6. Use a resolution supported by the selected model. |

For MiniMax-H3, Pika H3 Flex and HunyuanVideo 1.5 text-to-video, supply both dimensions or omit both. For HunyuanVideo 1.5 image-to-video, omit both so the input image determines the size. The Wan examples below use 832 × 480 or 480 × 832.

### Other input constraints

Use `pipeline_args` for extra settings supported by your model, such as `sampling_type`. Only use `negative_prompt` with models that support negative prompts and have guidance enabled.

| Model or task | Input constraints |
|---|---|
| MiniMax-H3 | Use 24 FPS and omit `negative_prompt` and `task_config.guidance_scale`. |
| MiniMax-H3 NF4 | For T2V, I2V and FLF2V select `transformer` and `text_encoder`. For R2V select `transformer_ref` and `text_encoder`. The `references` input selects the reference workflow. Quantization only determines which components to quantize. |
| MiniMax-H3 references | Up to 9 images, 3 videos and 3 audio clips, with at most 12 items total. Include at least one image or video. Reference image aspect ratios must be between 1:4 and 4:1. The MiniMax-H3 `references` format is unavailable for Pika H3 Flex. |
| Wan T2V / I2V / VACE and LucyEdit | Set `guidance_scale_2` only for models with a second guidance setting, such as the Wan A14B examples below. LucyEdit requires `video`. |
| Wan VACE | `mask_video` and `video` must have the same frame count. Use only images in `references`. |
| Wan Animate | Supply `image` and nonempty `animate.pose_video` and `animate.face_video`. `animate.prev_segment_conditioning_frames` must be 1 or 5. `num_frames` controls segment length. |
| Wan Animate 2 | Supply `video` for motion and `image` for appearance. Both must resolve to the same dimensions. |
| Helios / Helios Pyramid, Cosmos Video-to-World | `image` and `video` are mutually exclusive. Cosmos Video-to-World requires one. |
| Cosmos 2.5 | Predict with video accepts 1 or 2 `num_latent_conditional_frames`, requiring at least 1 or 5 source frames respectively. Transfer requires `conditional_frame_timestep` in [0, 1]. |
| Cosmos 3 distilled | Set `task_config.steps` to the exact step count specified by the model. Omitting it selects 30 steps. |
| Kandinsky S2V | Supply `image` and mono speech at 16 kHz via `audio`. Set both dimensions to multiples of 16 or omit both. Use at least 2 steps for the non-distilled model. Output follows the speech length. |
| Echo | Custom `sigmas` must be non-increasing with at least two entries and a final zero. |
| HunyuanVideo Framepack | `sampling_type` must be `vanilla` or `inverted_anti_drifting`. |
| Kandinsky 5 T2V / I2V | `max_sequence_length` cannot exceed 1024. |
| LTX2 | For `references`, use images or videos only. Positive `stg_scale` or `audio_stg_scale` requires nonempty `spatio_temporal_guidance_blocks` on models supporting STG. |
| SkyReels V2 Diffusion Forcing | When `num_frames` exceeds `base_num_frames`, set `overlap_history`. Long runs also check a configuration-dependent minimum `ar_step`. |
| AnyFlow FAR | Source video must have `4n + 1` frames. |
| Sana WM | Supply `image`, `prompt`, `intrinsics` and exactly one of `action` or `c2w`. Omit `width` and `height`. |
| Kandinsky 6 TI2VA | Supply `image` only with a model that supports image input. Enable `sample_audio` only if the selected model includes audio generation. |
| Stable Video Diffusion | Supply `image` and omit `prompt`. |

## Examples by VRAM tier and mode

Which checkpoint and quant to pick for each video mode and GPU class is listed in `crynux://guides/vram-models`. Create with `task_type=3` and the matching `min_vram`. Replace `"data:image/png;base64,..."` with real image data URLs.

### 24 GB — T2V — `Wan-AI/Wan2.2-TI2V-5B-Diffusers` BitsAndBytes NF4

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "Wan-AI/Wan2.2-TI2V-5B-Diffusers"},
  "dtype": "bfloat16",
  "prompt": "A golden retriever runs across a sunny meadow, camera tracking from the side, soft wind in the grass, cinematic natural lighting",
  "negative_prompt": "oversaturated, overexposed, static, blurry, low quality, jpeg artifacts, deformed, extra limbs, frozen frame, cluttered background",
  "task_config": {
    "width": 832,
    "height": 480,
    "num_frames": 49,
    "fps": 24,
    "steps": 20,
    "seed": 0,
    "guidance_scale": 5.0
  },
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

### 24 GB — I2V — same TI2V-5B + `image`

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "Wan-AI/Wan2.2-TI2V-5B-Diffusers"},
  "dtype": "bfloat16",
  "prompt": "The yellow sun slowly rises over a calm blue lake, gentle ripples on the water, soft morning mist, smooth camera push-in",
  "negative_prompt": "oversaturated, overexposed, static, blurry, low quality, jpeg artifacts, deformed, frozen frame, cluttered background",
  "image": "data:image/png;base64,...",
  "task_config": {
    "width": 832,
    "height": 480,
    "num_frames": 49,
    "fps": 24,
    "steps": 20,
    "seed": 0,
    "guidance_scale": 5.0
  },
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

### 24 GB — FLF2V — `Wan-AI/Wan2.1-FLF2V-14B-720P-Diffusers` BitsAndBytes NF4

Prefer about 480p landscape (for example `832x480`) on 24 GB.

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "Wan-AI/Wan2.1-FLF2V-14B-720P-Diffusers"},
  "dtype": "bfloat16",
  "prompt": "Smooth continuous motion between the first and last frames, cinematic lighting",
  "negative_prompt": "oversaturated, overexposed, static, blurry, low quality, jpeg artifacts, deformed, extra limbs, frozen frame, morphing face, sudden cut, discontinuous motion",
  "image": "data:image/png;base64,...",
  "last_image": "data:image/png;base64,...",
  "task_config": {
    "width": 832,
    "height": 480,
    "num_frames": 81,
    "fps": 16,
    "steps": 30,
    "seed": 0,
    "guidance_scale": 5.5
  },
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

### 32 GB / 80 GB — T2V — `Wan-AI/Wan2.2-T2V-A14B-Diffusers` BitsAndBytes NF4

Do not use this A14B stack on 24 GB.

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "Wan-AI/Wan2.2-T2V-A14B-Diffusers"},
  "dtype": "bfloat16",
  "prompt": "Two anthropomorphic cats in comfy boxing gear fight on a spotlighted stage, dynamic camera orbit, cinematic lighting",
  "negative_prompt": "oversaturated, overexposed, static, blurry, low quality, jpeg artifacts, deformed, extra limbs, frozen frame, cluttered background",
  "task_config": {
    "width": 832,
    "height": 480,
    "num_frames": 81,
    "fps": 16,
    "steps": 40,
    "seed": 0,
    "guidance_scale": 4.0
  },
  "pipeline_args": {"guidance_scale_2": 3.0},
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer", "transformer_2", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

### 32 GB / 80 GB — I2V — `Wan-AI/Wan2.2-I2V-A14B-Diffusers` BitsAndBytes NF4

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "Wan-AI/Wan2.2-I2V-A14B-Diffusers"},
  "dtype": "bfloat16",
  "prompt": "The camera slowly pushes in while the subject turns to smile",
  "negative_prompt": "oversaturated, overexposed, static, blurry, low quality, jpeg artifacts, deformed, frozen frame, cluttered background",
  "image": "data:image/png;base64,...",
  "task_config": {
    "width": 832,
    "height": 480,
    "num_frames": 81,
    "fps": 16,
    "steps": 40,
    "seed": 0,
    "guidance_scale": 4.0
  },
  "pipeline_args": {"guidance_scale_2": 3.0},
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer", "transformer_2", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

### 32 GB / 80 GB — FLF2V — `Wan-AI/Wan2.2-I2V-A14B-Diffusers` BitsAndBytes NF4

Same checkpoint as I2V-A14B; add `last_image`. On 32 GB you may also keep the 24 GB Wan2.1 FLF2V BitsAndBytes NF4 stack.

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "Wan-AI/Wan2.2-I2V-A14B-Diffusers"},
  "dtype": "bfloat16",
  "prompt": "Smooth continuous motion between the first and last frames, cinematic lighting",
  "negative_prompt": "oversaturated, overexposed, static, blurry, low quality, jpeg artifacts, deformed, extra limbs, frozen frame, morphing face, sudden cut, discontinuous motion",
  "image": "data:image/png;base64,...",
  "last_image": "data:image/png;base64,...",
  "task_config": {
    "width": 832,
    "height": 480,
    "num_frames": 81,
    "fps": 16,
    "steps": 30,
    "seed": 0,
    "guidance_scale": 4.0
  },
  "pipeline_args": {"guidance_scale_2": 3.0},
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer", "transformer_2", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

### 96 GB — T2V — `Wan-AI/Wan2.2-T2V-A14B-Diffusers` bf16

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "Wan-AI/Wan2.2-T2V-A14B-Diffusers"},
  "dtype": "bfloat16",
  "prompt": "Two anthropomorphic cats in comfy boxing gear fight on a spotlighted stage, dynamic camera orbit, cinematic lighting",
  "negative_prompt": "oversaturated, overexposed, static, blurry, low quality, jpeg artifacts, deformed, extra limbs, frozen frame, cluttered background",
  "task_config": {
    "width": 832,
    "height": 480,
    "num_frames": 49,
    "fps": 16,
    "steps": 40,
    "seed": 0,
    "guidance_scale": 4.0
  },
  "pipeline_args": {"guidance_scale_2": 3.0},
  "quantization_config": null
}
```

### 96 GB — I2V — `Wan-AI/Wan2.2-I2V-A14B-Diffusers` bf16

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "Wan-AI/Wan2.2-I2V-A14B-Diffusers"},
  "dtype": "bfloat16",
  "prompt": "The camera slowly pushes in while the subject turns to smile",
  "negative_prompt": "oversaturated, overexposed, static, blurry, low quality, jpeg artifacts, deformed, frozen frame, cluttered background",
  "image": "data:image/png;base64,...",
  "task_config": {
    "width": 832,
    "height": 480,
    "num_frames": 49,
    "fps": 16,
    "steps": 40,
    "seed": 0,
    "guidance_scale": 4.0
  },
  "pipeline_args": {"guidance_scale_2": 3.0},
  "quantization_config": null
}
```

### 96 GB — FLF2V — `Wan-AI/Wan2.2-I2V-A14B-Diffusers` bf16

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "Wan-AI/Wan2.2-I2V-A14B-Diffusers"},
  "dtype": "bfloat16",
  "prompt": "Smooth continuous motion between the first and last frames, cinematic lighting",
  "negative_prompt": "oversaturated, overexposed, static, blurry, low quality, jpeg artifacts, deformed, extra limbs, frozen frame, morphing face, sudden cut, discontinuous motion",
  "image": "data:image/png;base64,...",
  "last_image": "data:image/png;base64,...",
  "task_config": {
    "width": 480,
    "height": 832,
    "num_frames": 81,
    "fps": 16,
    "steps": 30,
    "seed": 0,
    "guidance_scale": 4.0
  },
  "pipeline_args": {"guidance_scale_2": 3.0},
  "quantization_config": null
}
```

### >70 GB — T2V — `MiniMaxAI/MiniMax-H3` BitsAndBytes NF4

With audio. Create with `min_vram` greater than `70` (use `71`). See [Model-specific requirements](#model-specific-requirements) for H3 settings. Put spoken lines in `<d>[English] ...</d>`; keep them short enough for the clip; describe visuals, room tone / SFX, and music in the same prompt (for example `integrated_multimodal_description`, `overall_soundscape`, `non_diegetic_music`).

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "MiniMaxAI/MiniMax-H3"},
  "dtype": "bfloat16",
  "prompt": "integrated_multimodal_description: [Shot 1] A golden retriever runs across a sunny meadow. Soft wind in the grass. A narrator with a calm male voice (S1) says: <d>[English] Morning light finds the trail.</d>\noverall_soundscape: Wind, distant birds, paws on grass, and the spoken line.\nnon_diegetic_music: N/A",
  "task_config": {
    "width": 832,
    "height": 480,
    "num_frames": 124,
    "fps": 24,
    "steps": 50,
    "seed": 0
  },
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

### >70 GB — I2V — `MiniMaxAI/MiniMax-H3` BitsAndBytes NF4

Same checkpoint, quant, create `min_vram` greater than `70` (use `71`), and H3 constraints as the T2V example; prompt + `image` (with audio).

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "MiniMaxAI/MiniMax-H3"},
  "dtype": "bfloat16",
  "prompt": "integrated_multimodal_description: [Shot 1] Photorealistic medium shot, static camera. A barista behind a cafe counter pours espresso from the start frame, then looks up and says with a clear female voice (S1): <d>[English] Your order is ready.</d> Her mouth moves in sync with the line.\noverall_soundscape: Soft cafe room tone, espresso machine hiss, cup on saucer, and her spoken voice.\nnon_diegetic_music: N/A",
  "image": "data:image/png;base64,...",
  "task_config": {
    "width": 576,
    "height": 1024,
    "num_frames": 124,
    "fps": 24,
    "steps": 50,
    "seed": 1
  },
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

### >70 GB — FLF2V — `MiniMaxAI/MiniMax-H3` BitsAndBytes NF4

Same checkpoint, quant, create `min_vram` greater than `70` (use `71`), and H3 constraints as the T2V example; prompt + `image` + `last_image` (with audio).

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "MiniMaxAI/MiniMax-H3"},
  "dtype": "bfloat16",
  "prompt": "How the reference pictures align with the target video — Picture 1 aligns with the 0.00-second mark; Picture 2 aligns with the 5.17-second mark.\n\nintegrated_multimodal_description: [Shot 1] Photorealistic medium shot, static camera. A barista behind a cafe counter pours espresso, then looks up and says with a clear female voice (S1): <d>[English] Your order is ready.</d> Her mouth moves in sync with the line.\noverall_soundscape: Soft cafe room tone, espresso machine hiss, cup on saucer, and her spoken voice.\nnon_diegetic_music: N/A",
  "image": "data:image/png;base64,...",
  "last_image": "data:image/png;base64,...",
  "task_config": {
    "width": 576,
    "height": 1024,
    "num_frames": 124,
    "fps": 24,
    "steps": 50,
    "seed": 1
  },
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

### >70 GB — R2V — `MiniMaxAI/MiniMax-H3` BitsAndBytes NF4

Same H3 constraints and create `min_vram` greater than `70` (use `71`) as the T2V example (with audio). Use `references` (ordered image / video / audio items), not `image` / `last_image`. Bind prompt tags such as `<Picture 1>` to list order. Quantize `transformer_ref` and `text_encoder` (this mode loads `transformer_ref`, not `transformer`).

```json
{
  "version": "{{video_version}}",
  "base_model": {"name": "MiniMaxAI/MiniMax-H3"},
  "dtype": "bfloat16",
  "prompt": "integrated_multimodal_description: [Shot 1] The person from <Picture 1> stands in the room from <Picture 2>, looks toward the camera, and says with a clear female voice (S1): <d>[English] Welcome in.</d> Her mouth moves in sync with the line.\noverall_soundscape: Soft room tone and her spoken voice.\nnon_diegetic_music: N/A",
  "references": [
    {"type": "image", "data": "data:image/png;base64,..."},
    {"type": "image", "data": "data:image/png;base64,..."}
  ],
  "task_config": {
    "width": 576,
    "height": 1024,
    "num_frames": 124,
    "fps": 24,
    "steps": 50,
    "seed": 2
  },
  "quantization_config": {
    "quant_method": "bitsandbytes",
    "components_to_quantize": ["transformer_ref", "text_encoder"],
    "quant_kwargs": {
      "load_in_4bit": true,
      "bnb_4bit_quant_type": "nf4",
      "bnb_4bit_compute_dtype": "bfloat16",
      "bnb_4bit_use_double_quant": false
    }
  }
}
```

More examples: https://github.com/crynux-network/stable-diffusion-task/tree/main/examples
