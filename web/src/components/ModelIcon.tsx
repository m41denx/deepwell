import { Box, Database } from "lucide-react";
import { cn } from "@/lib/utils";

import deepseekColor from "@lobehub/icons-static-svg/icons/deepseek-color.svg";
import qwenColor from "@lobehub/icons-static-svg/icons/qwen-color.svg";
import gemmaColor from "@lobehub/icons-static-svg/icons/gemma-color.svg";
import googleColor from "@lobehub/icons-static-svg/icons/google-color.svg";
import hunyuanColor from "@lobehub/icons-static-svg/icons/hunyuan-color.svg";
import metaColor from "@lobehub/icons-static-svg/icons/meta-color.svg";
import mistralColor from "@lobehub/icons-static-svg/icons/mistral-color.svg";
import chatglmColor from "@lobehub/icons-static-svg/icons/chatglm-color.svg";
import kimiColor from "@lobehub/icons-static-svg/icons/kimi-color.svg";
import minimaxColor from "@lobehub/icons-static-svg/icons/minimax-color.svg";
import microsoftColor from "@lobehub/icons-static-svg/icons/microsoft-color.svg";
import nvidiaColor from "@lobehub/icons-static-svg/icons/nvidia-color.svg";
import cohereColor from "@lobehub/icons-static-svg/icons/cohere-color.svg";
import ayaColor from "@lobehub/icons-static-svg/icons/aya-color.svg";
import baiduColor from "@lobehub/icons-static-svg/icons/baidu-color.svg";
import openaiMono from "@lobehub/icons-static-svg/icons/openai.svg";
import anthropicMono from "@lobehub/icons-static-svg/icons/anthropic.svg";
import unslothColor from "@lobehub/icons-static-svg/icons/unsloth-color.svg";
import huggingfaceColor from "@lobehub/icons-static-svg/icons/huggingface-color.svg";
import ibmMono from "@lobehub/icons-static-svg/icons/ibm.svg";
import stepfunColor from "@lobehub/icons-static-svg/icons/stepfun-color.svg";
import alibabaColor from "@lobehub/icons-static-svg/icons/alibaba-color.svg";
import fluxMono from "@lobehub/icons-static-svg/icons/flux.svg";
import stabilityColor from "@lobehub/icons-static-svg/icons/stability-color.svg";
import yiColor from "@lobehub/icons-static-svg/icons/yi-color.svg";
import internlmColor from "@lobehub/icons-static-svg/icons/internlm-color.svg";
import liquidMono from "@lobehub/icons-static-svg/icons/liquid.svg";
import grokMono from "@lobehub/icons-static-svg/icons/grok.svg";
import tiiColor from "@lobehub/icons-static-svg/icons/tii-color.svg";
import lgColor from "@lobehub/icons-static-svg/icons/lg-color.svg";
import snowflakeColor from "@lobehub/icons-static-svg/icons/snowflake-color.svg";

interface IconMatch {
  src: string;
  label: string;
  monochrome?: boolean;
}

const FAMILY_RULES: Array<{ test: RegExp; match: IconMatch }> = [
  // Match model family in repo name first (so unsloth/DeepSeek-R1-GGUF gets DeepSeek icon, like Unsloth Desktop!)
  { test: /deepseek/i, match: { src: deepseekColor, label: "DeepSeek" } },
  { test: /qwen|qwq|qvq/i, match: { src: qwenColor, label: "Qwen" } },
  { test: /gemma|paligemma|codegemma|shieldgemma|medgemma|diffusiongemma/i, match: { src: gemmaColor, label: "Gemma" } },
  { test: /hunyuan|\bhy[-_.]?4\b|\bhy[-_.]?3\b|\bh3-/i, match: { src: hunyuanColor, label: "Hunyuan" } },
  { test: /llama|codellama/i, match: { src: metaColor, label: "Meta Llama" } },
  { test: /mistral|mixtral|ministral|devstral|pixtral|mathstral|codestral|magistral|nemochonk|voxtral/i, match: { src: mistralColor, label: "Mistral" } },
  { test: /\bglm\b|glm[-_.]?\d|chatglm|cogvlm|zhipu|zai-org/i, match: { src: chatglmColor, label: "GLM" } },
  { test: /kimi|moonshot/i, match: { src: kimiColor, label: "Kimi" } },
  { test: /minimax/i, match: { src: minimaxColor, label: "MiniMax" } },
  { test: /\bphi[-_.]?\d|\bphi[-_.]?mini|\bphi[-_.]?medium|florence|wizardlm/i, match: { src: microsoftColor, label: "Microsoft Phi" } },
  { test: /nemotron|parakeet|canary|cosmos/i, match: { src: nvidiaColor, label: "NVIDIA" } },
  { test: /\baya[-_.]|aya-expanse/i, match: { src: ayaColor, label: "Cohere Aya" } },
  { test: /command[-_.]?[ra]|c4ai|cohere/i, match: { src: cohereColor, label: "Cohere" } },
  { test: /ernie|paddle/i, match: { src: baiduColor, label: "Baidu ERNIE" } },
  { test: /gpt[-_.]?oss|whisper|clip-vit/i, match: { src: openaiMono, label: "OpenAI", monochrome: true } },
  { test: /claude/i, match: { src: anthropicMono, label: "Anthropic", monochrome: true } },
  { test: /granite/i, match: { src: ibmMono, label: "IBM Granite", monochrome: true } },
  { test: /\bstep[-_.]?\d|stepfun/i, match: { src: stepfunColor, label: "StepFun" } },
  { test: /\bflux\b|flux[-_.]?\d|black-forest-labs/i, match: { src: fluxMono, label: "FLUX", monochrome: true } },
  { test: /stable-diffusion|sdxl|sd3|stabilityai/i, match: { src: stabilityColor, label: "Stability AI" } },
  { test: /\byi[-_.]?\d|01-ai/i, match: { src: yiColor, label: "Yi" } },
  { test: /internlm|internvl/i, match: { src: internlmColor, label: "InternLM" } },
  { test: /\blfm[-_.]?\d|liquidai/i, match: { src: liquidMono, label: "Liquid AI", monochrome: true } },
  { test: /grok/i, match: { src: grokMono, label: "xAI Grok", monochrome: true } },
  { test: /falcon/i, match: { src: tiiColor, label: "Falcon" } },
  { test: /exaone/i, match: { src: lgColor, label: "EXAONE" } },
  { test: /arctic/i, match: { src: snowflakeColor, label: "Snowflake Arctic" } },
  { test: /\bwan[-_.]?\d|marco-o1/i, match: { src: alibabaColor, label: "Alibaba" } },
  { test: /smollm|smolvlm|idefics|zephyr/i, match: { src: huggingfaceColor, label: "Hugging Face" } },
];

const ORG_RULES: Array<{ test: RegExp; match: IconMatch }> = [
  { test: /^deepseek-ai$/i, match: { src: deepseekColor, label: "DeepSeek" } },
  { test: /^qwen$/i, match: { src: qwenColor, label: "Qwen" } },
  { test: /^google$/i, match: { src: googleColor, label: "Google" } },
  { test: /^tencent$/i, match: { src: hunyuanColor, label: "Tencent Hunyuan" } },
  { test: /^meta-llama$|^meta-models$|^facebook$/i, match: { src: metaColor, label: "Meta" } },
  { test: /^mistralai$/i, match: { src: mistralColor, label: "Mistral" } },
  { test: /^thudm$|^zai-org$/i, match: { src: chatglmColor, label: "Zhipu" } },
  { test: /^moonshotai$/i, match: { src: kimiColor, label: "Moonshot" } },
  { test: /^minimaxai$/i, match: { src: minimaxColor, label: "MiniMax" } },
  { test: /^microsoft$/i, match: { src: microsoftColor, label: "Microsoft" } },
  { test: /^nvidia$/i, match: { src: nvidiaColor, label: "NVIDIA" } },
  { test: /^coherelabs$|^cohereforai$/i, match: { src: cohereColor, label: "Cohere" } },
  { test: /^baidu$/i, match: { src: baiduColor, label: "Baidu" } },
  { test: /^openai$/i, match: { src: openaiMono, label: "OpenAI", monochrome: true } },
  { test: /^anthropic$/i, match: { src: anthropicMono, label: "Anthropic", monochrome: true } },
  { test: /^ibm-granite$/i, match: { src: ibmMono, label: "IBM", monochrome: true } },
  { test: /^stepfun-ai$/i, match: { src: stepfunColor, label: "StepFun" } },
  { test: /^unsloth$/i, match: { src: unslothColor, label: "Unsloth" } },
  { test: /^huggingfaceh4$|^huggingfacetb$|^huggingface$/i, match: { src: huggingfaceColor, label: "Hugging Face" } },
  { test: /^liquidai$/i, match: { src: liquidMono, label: "Liquid AI", monochrome: true } },
  { test: /^xai-org$/i, match: { src: grokMono, label: "xAI", monochrome: true } },
  { test: /^tiiuae$/i, match: { src: tiiColor, label: "TII" } },
  { test: /^lgai-exaone$/i, match: { src: lgColor, label: "LG AI" } },
  { test: /^snowflake$/i, match: { src: snowflakeColor, label: "Snowflake" } },
];

export function matchModelIcon(repoId: string): IconMatch | null {
  if (!repoId) return null;
  const slash = repoId.indexOf("/");
  const org = slash > 0 ? repoId.slice(0, slash) : "";
  const modelName = slash > 0 ? repoId.slice(slash + 1) : repoId;

  for (const rule of FAMILY_RULES) {
    if (rule.test.test(modelName)) return rule.match;
  }
  for (const rule of FAMILY_RULES) {
    if (rule.test.test(repoId)) return rule.match;
  }
  if (org) {
    for (const rule of ORG_RULES) {
      if (rule.test.test(org)) return rule.match;
    }
  }
  return null;
}

interface ModelIconProps {
  repoId: string;
  kind?: "model" | "dataset" | string;
  size?: "sm" | "md" | "card" | "lg";
  className?: string;
}

export function ModelIcon({ repoId, kind = "model", size = "md", className }: ModelIconProps) {
  const tileSize =
    size === "sm"
      ? "size-5 rounded-md"
      : size === "card"
        ? "size-8 rounded-lg"
        : size === "lg"
          ? "size-9 rounded-xl"
          : "size-6 rounded-md";
  const imgSize =
    size === "sm" ? "size-3.5" : size === "card" || size === "lg" ? "size-5" : "size-4";

  if (kind === "dataset") {
    return (
      <span
        className={cn(
          "inline-flex shrink-0 items-center justify-center border border-white/[0.08] bg-white/[0.03] text-zinc-400",
          tileSize,
          className,
        )}
        title="Dataset"
      >
        <Database className={imgSize} strokeWidth={1.75} />
      </span>
    );
  }

  const matched = matchModelIcon(repoId);
  if (!matched) {
    return (
      <span
        className={cn(
          "inline-flex shrink-0 items-center justify-center border border-white/[0.08] bg-white/[0.03] text-zinc-400",
          tileSize,
          className,
        )}
        title="Model"
      >
        <Box className={imgSize} strokeWidth={1.75} />
      </span>
    );
  }

  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center justify-center border border-white/[0.08] bg-white/[0.04]",
        tileSize,
        className,
      )}
      title={matched.label}
    >
      <img
        src={matched.src}
        alt={matched.label}
        className={cn(
          "object-contain",
          imgSize,
          matched.monochrome && "invert opacity-90",
        )}
      />
    </span>
  );
}
