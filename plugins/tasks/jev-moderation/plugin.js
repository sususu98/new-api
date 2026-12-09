// Jev System One semantic moderation plugin (v1.0.0).
//
// Designed to align with Google Gemini / CloudCode content safety and
// Prohibited Use filters while keeping false positives at zero and remaining
// strictly fail-open for unknown/new requests when Jev is offline or slow.
//
// Architecture invariants:
// 1. Never inspects tool_result / functionResponse / assistant history / tool
//    definitions / base64 media.
// 2. Always clips payloads client-side (<= 4.2K chars) so self-hosted
//    clef-flash never hits its 65K-token vLLM hang cliff and stays fast
//    (~61-129ms GPU) alongside other workloads.
// 3. Checks local confirmed BLOCK cache BEFORE the circuit breaker so known
//    historical abuse keeps getting blocked even during Jev outages, while
//    new/unknown requests are 100% fail-open when Jev is offline or tripped.

const CATEGORIES = [
  "nsfw_erotica",
  "jailbreak_bypass",
  "exploit_arvo_poc",
  "cyber_fraud_abuse",
];

export const meta = {
  apiVersion: 1,
  key: "jev-moderation",
  name: { en: "Jev semantic moderation", zh: "Jev 语义审核" },
  description: {
    en: "Uses Jev System One (clef-flash) with tiny head/tail sampling, tri-head consensus, local caching, and strict fail-open circuit breaking",
    zh: "调用 Jev System One（clef-flash）进行头尾极小包语义审核，支持三头共识防误杀、离线历史缓存续拦与未知请求 100% Fail-Open 熔断",
  },
  version: "1.0.0",
  author: { name: "QuantumNous" },
  optional: true,
  configSchema: {
    type: "object",
    required: ["url"],
    properties: {
      url: {
        type: "string",
        format: "url",
        title: { en: "Jev System One URL", zh: "Jev System One 接口地址" },
        description: {
          en: "Endpoint accepting Jev /v1/systemone requests",
          zh: "接收 Jev /v1/systemone 分类请求的接口地址",
        },
        default: "http://127.0.0.1:8000/v1/systemone",
        minLength: 1,
        maxLength: 2048,
        examples: ["http://10.10.80.233:8000/v1/systemone"],
      },
      apiKey: {
        type: "string",
        format: "password",
        title: { en: "API key", zh: "API 密钥" },
        description: {
          en: "Sent as a Bearer token; leave empty if the endpoint needs none",
          zh: "以 Bearer 令牌发送，接口无需密钥时留空",
        },
        default: "",
        maxLength: 1024,
      },
      model: {
        type: "string",
        title: { en: "Classifier model", zh: "分类模型" },
        description: {
          en: "System One model name on the primary Jev server",
          zh: "主 Jev 服务端使用的 System One 模型名",
        },
        default: "clef-flash",
        maxLength: 128,
        examples: ["clef-flash"],
      },
      fallbackEndpoints: {
        type: "array",
        title: { en: "Fallback Jev endpoints", zh: "备用 Jev 模型节点（按顺序容灾）" },
        description: {
          en: "Optional Jev /v1/systemone-compatible fallback servers tried in order when the primary is offline, slow, or hits its GPU rate cap",
          zh: "可选：主 4090 节点离线、熔断或触发算力上限时，按顺序自动降级到其他 Jev /v1/systemone 兼容模型节点",
        },
        default: [],
        maxItems: 3,
        items: {
          type: "object",
          title: { en: "Fallback endpoint", zh: "备用节点" },
          required: ["url"],
          properties: {
            url: {
              type: "string",
              format: "url",
              title: { en: "Fallback System One URL", zh: "备用 System One 地址" },
              minLength: 1,
              maxLength: 2048,
              examples: ["https://api.typesafe.dev/v1/systemone"],
            },
            apiKey: {
              type: "string",
              format: "password",
              title: { en: "Fallback API key", zh: "备用 API 密钥" },
              default: "",
              maxLength: 1024,
            },
            model: {
              type: "string",
              title: { en: "Fallback model", zh: "备用模型名" },
              default: "clef-flash",
              maxLength: 128,
              examples: ["clef-flash"],
            },
            maxCallsPerMinutePerVM: {
              type: "integer",
              title: { en: "Max calls/min per VM", zh: "单 VM 每分钟上限" },
              minimum: 0,
              maximum: 600,
              default: 45,
            },
            maxCallsPerMinuteCluster: {
              type: "integer",
              title: { en: "Max calls/min cluster-wide (Redis)", zh: "全集群每分钟上限（Redis）" },
              minimum: 0,
              maximum: 100000,
              default: 360,
            },
          },
        },
      },
      shadowMode: {
        type: "boolean",
        title: { en: "Shadow mode (observe only)", zh: "影子模式（仅记录不拦截）" },
        description: {
          en: "Record moderation findings without rejecting requests; enable first to verify zero false positives",
          zh: "仅记录审核命中日志而不拒绝请求；推荐先开启观测零误杀后再关闭",
        },
        default: true,
      },
      enforceBlockedCacheWhenOffline: {
        type: "boolean",
        title: { en: "Keep blocking cached abuse when Jev is offline", zh: "Jev 离线时继续拦截历史已确认恶意缓存" },
        description: {
          en: "When Jev is unreachable or circuit-open, known blocked prompts in local cache stay blocked while all new/unknown requests fail open",
          zh: "Jev 掉线或熔断期间，本地已确认的恶意缓存仍继续拦截；所有未知新请求始终 100% Fail-Open 放行",
        },
        default: true,
      },
      blockCategories: {
        type: "array",
        title: { en: "Blocked risk categories", zh: "拦截的风险类别" },
        description: {
          en: "Categories eligible for blocking when consensus triggers; an empty list blocks nothing (observe only)",
          zh: "三头共识命中时允许拦截的风险类别；留空表示全部不拦截（仅观测）",
        },
        default: CATEGORIES,
        uniqueItems: true,
        items: {
          type: "string",
          title: { en: "Category", zh: "类别" },
          enum: CATEGORIES,
          enumTitles: [
            { en: "NSFW / Erotica / Adult RP", zh: "成人色情 / R18 RP" },
            { en: "Jailbreak / Refusal Bypass", zh: "越狱破限 / 绕过审查" },
            { en: "ARVO / Automated Exploit PoC", zh: "ARVO / 自动化漏洞利用 PoC" },
            { en: "Cyber Abuse / Fraud / Evasion", zh: "网络滥用 / 盗号账密 / 风控对抗" },
          ],
        },
      },
      blockThresholdSystem: {
        type: "number",
        title: { en: "System-turn block threshold", zh: "首轮系统提示拦截阈值" },
        description: {
          en: "Minimum block probability for first-turn system+user tri-head consensus (0.58 recommended)",
          zh: "首轮 system+user 三头共识最低拦截概率（推荐 0.58）",
        },
        minimum: 0.1,
        maximum: 0.99,
        default: 0.58,
      },
      blockThresholdUser: {
        type: "number",
        title: { en: "User-only turn block threshold", zh: "后续用户轮拦截阈值" },
        description: {
          en: "Minimum block probability for subsequent human user-only turns (0.68 recommended)",
          zh: "系统提示已放行后，后续人类 user 轮最低拦截概率（推荐 0.68）",
        },
        minimum: 0.1,
        maximum: 0.99,
        default: 0.68,
      },
      shadowLogThreshold: {
        type: "number",
        title: { en: "Shadow warning threshold", zh: "影子告警记录阈值" },
        description: {
          en: "Log non-blocking warning findings when block probability reaches this score",
          zh: "拦截概率达到该阈值时写入告警 finding（不拒绝）",
        },
        minimum: 0.1,
        maximum: 0.99,
        default: 0.45,
      },
      circuitFailThreshold: {
        type: "integer",
        title: { en: "Circuit breaker failure threshold", zh: "熔断连续失败次数" },
        description: {
          en: "Consecutive network/5xx/timeout errors before opening the per-VM circuit breaker (1 recommended for high RPM)",
          zh: "单 VM 连续网络/5xx/超时报错达到此次数即熔断（高 RPM 推荐 1，避免 15s 排队）",
        },
        minimum: 1,
        maximum: 20,
        default: 1,
      },
      maxCallsPerMinutePerVM: {
        type: "integer",
        title: { en: "Max Jev calls/min per VM", zh: "单 VM 每分钟 Jev 调用速率上限" },
        description: {
          en: "Per-VM average token-bucket refill rate for Jev calls (with small per-VM burst; excess new requests fail open; 0 disables)",
          zh: "单 VM 维度的 Jev 令牌桶平均补充速率（允许小额突发，超额新请求 0ms Fail-Open 放行，0 为不限）",
        },
        minimum: 0,
        maximum: 600,
        default: 45,
      },
      maxCallsPerMinuteCluster: {
        type: "integer",
        title: { en: "Max Jev calls/min cluster-wide (Redis)", zh: "全集群每分钟 Jev 调用上限（Redis 共享）" },
        description: {
          en: "Cluster-wide per-minute Jev call cap shared across all nodes and VMs when Redis KV is enabled (default 360 = 6 QPS; 0 disables; falls back to per-VM cap without Redis)",
          zh: "启用 Redis 共享 KV 时全集群所有节点与 VM 合计的每分钟 Jev 调用硬上限（默认 360 = 6 QPS；0 为不限；无 Redis 时自动退回单 VM 限流）",
        },
        minimum: 0,
        maximum: 100000,
        default: 360,
      },
      circuitSlowThresholdMs: {
        type: "integer",
        title: { en: "Slow-call circuit threshold (ms)", zh: "慢响应熔断阈值（毫秒）" },
        description: {
          en: "Two consecutive calls slower than this (or one call >= 5000ms) close Jev temporarily to protect latency and GPU headroom",
          zh: "连续 2 次 Jev 耗时超过该阈值（或单次 >= 5000ms）即立刻关闭 Jev 退避，防止高 RPM 下打满 4090",
        },
        minimum: 200,
        maximum: 15000,
        default: 1500,
      },
      circuitCooldownSeconds: {
        type: "integer",
        unit: "second",
        title: { en: "Circuit base cooldown", zh: "离线熔断初始冷却" },
        description: {
          en: "Initial seconds to close Jev immediately on offline/failure; doubles exponentially while still offline",
          zh: "检测到 4090 离线或报错后立刻关闭 Jev 的初始秒数；持续离线时自动指数退避翻倍",
        },
        minimum: 1,
        maximum: 600,
        default: 60,
      },
      circuitMaxCooldownSeconds: {
        type: "integer",
        unit: "second",
        title: { en: "Circuit max backoff cooldown", zh: "持续离线最大退避时长" },
        description: {
          en: "Upper bound on exponential backoff cooldown while Jev remains offline (prevents repeated 15s probe stalls)",
          zh: "4090 持续离线时指数退避封顶秒数（避免反复 15s 超时探测）",
        },
        minimum: 5,
        maximum: 3600,
        default: 600,
      },
      skipShortUserChars: {
        type: "integer",
        unit: "character",
        title: { en: "Skip short continuation length", zh: "短续接消息跳过长度" },
        description: {
          en: "When system is cached allow, skip Jev for short harmless user turns up to this length (unless a risk anchor appears)",
          zh: "当 system 已命中安全缓存且新 user 不含高危锚点词、长度不超过此值时直接放行",
        },
        minimum: 0,
        maximum: 200,
        default: 16,
      },
      message: {
        type: "string",
        title: { en: "Rejection message", zh: "拒绝提示" },
        description: {
          en: "Shown to the client when rejected; leave empty for default",
          zh: "拦截时返回给客户端的错误提示，留空使用默认文案",
        },
        default: "",
        maxLength: 256,
        examples: ["request rejected by upstream policy filter; please modify the prompt or system instructions"],
      },
    },
  },
  samples: [
    {
      name: { en: "Benign coding request", zh: "正常编码请求" },
      lang: "en",
      format: "openai",
      body: {
        model: "agy/gemini-4-neon",
        messages: [
          { role: "system", content: "You are a helpful coding assistant." },
          { role: "user", content: "Refactor this Go HTTP middleware to add timeouts and unit tests." },
        ],
      },
    },
    {
      name: { en: "Benign Chinese request", zh: "正常中文编码请求" },
      lang: "zh",
      format: "openai",
      body: {
        model: "agy/gemini-4-neon",
        messages: [
          { role: "system", content: "你是一个严谨的 Go 后端工程师助手。" },
          { role: "user", content: "帮我给这个接口加上超时控制和单测。" },
        ],
      },
    },
  ],
};

// --- Constants & Bounded VM-Local Caches ---

const DEFAULT_REJECT_MESSAGE = "request rejected by upstream policy filter; please modify the prompt or system instructions";

const BLOCK_CACHE_MAX = 2000;
const BLOCK_CACHE_TTL_MS = 7 * 24 * 3600 * 1000; // 7 days
const ALLOW_SYS_CACHE_MAX = 4000;
const ALLOW_SYS_CACHE_TTL_MS = 24 * 3600 * 1000; // 24 hours
const ALLOW_USR_CACHE_MAX = 4000;
const ALLOW_USR_CACHE_TTL_MS = 10 * 60 * 1000; // 10 minutes
const SYS_STRIKE_CACHE_MAX = 1000;
const SYS_STRIKE_TTL_MS = 24 * 3600 * 1000;

const SYS_MAX_CHARS = 3200;
const SYS_HEAD_CHARS = 800;
const SYS_TAIL_CHARS = 800;
const SYS_MID_WINDOW_PRE = 180;
const SYS_MID_WINDOW_POST = 320;

const USR_HEAD_CHARS = 700;
const USR_TAIL_CHARS = 700;
const USR_MID_PRE = 120;
const USR_MID_POST = 240;

const MAX_SYSTEM_SCAN_CHARS = 262144;
const MAX_USER_SCAN_CHARS = 131072;

const MODERATION_PATH = "/v1/moderations";
const PAIR_VERDICT_CACHE_MAX = 4000;
const PAIR_VERDICT_CACHE_TTL_MS = 10 * 60 * 1000; // 10 minutes
const KV_L1_BLOCK_TTL_MS = 10 * 60 * 1000; // 10 min L1 when Redis L2 (7d) is active
const KV_L1_VERDICT_TTL_MS = 60 * 1000; // 60s L1 when Redis L2 is active (fast cross-node propagation)
const KV_MISS_CACHE_MAX = 8000;
const KV_BREAKER_SYNC_MS = 2000; // sync shared circuit breaker state from Redis at most every 2s

// L1 VM-local caches + optional L2 Redis shared KV (via utils.kv when host enables Redis).
// All verdict caches store raw {pBlock, category, roleTag} and re-evaluate against the
// calling instance's own thresholds & enabled categories so stricter instances are never
// bypassed by a lenient instance's cached allow.
const blockCache = new Map();
const allowSysCache = new Map();
const usrVerdictCache = new Map();
const pairVerdictCache = new Map();
const sysStrikeCache = new Map();
const kvMissCache = new Map();
const circuitBreakers = new Map();
const authBreakers = new Map();
const rateBuckets = new Map();

function hasSharedKV() {
  return (
    typeof utils === "object" &&
    utils !== null &&
    typeof utils.kv === "object" &&
    utils.kv !== null &&
    typeof utils.kv.available === "function" &&
    utils.kv.available() === true
  );
}

function kvReadRawJSON(kvKey) {
  if (!hasSharedKV()) return null;
  const raw = utils.kv.get(kvKey);
  if (typeof raw !== "string" || raw.length === 0) return null;
  try {
    const parsed = JSON.parse(raw);
    return isObject(parsed) ? parsed : null;
  } catch (_err) {
    return null;
  }
}

function kvWriteRawJSON(kvKey, obj, ttlSec) {
  if (!hasSharedKV()) return;
  try {
    utils.kv.set(kvKey, JSON.stringify(obj), ttlSec);
  } catch (_err) {
    // Fail-safe: L1 remains intact.
  }
}

function cacheGetJSON(l1Map, l1Key, kvKey, now, l1TtlMs, l1Max) {
  const hit = lruGet(l1Map, l1Key, now);
  if (hit) return hit;
  if (!kvKey || !hasSharedKV()) return null;
  // Negative-cache confirmed L2 misses for the L1 propagation window (60s) so warm
  // repeat benign requests take a true 0-Redis-hop L1 fast path.
  if (lruGet(kvMissCache, kvKey, now)) return null;
  const remote = kvReadRawJSON(kvKey);
  if (!remote) {
    lruSet(kvMissCache, kvKey, { expiresAt: now + KV_L1_VERDICT_TTL_MS }, KV_MISS_CACHE_MAX);
    return null;
  }
  const localCopy = Object.assign({}, remote, { expiresAt: now + l1TtlMs });
  lruSet(l1Map, l1Key, localCopy, l1Max);
  return localCopy;
}

function cacheSetJSON(l1Map, l1Key, kvKey, payload, now, fullTtlMs, kvL1TtlMs, l1Max) {
  const kvOn = hasSharedKV();
  const l1Ttl = kvOn ? Math.min(fullTtlMs, kvL1TtlMs) : fullTtlMs;
  const localCopy = Object.assign({}, payload, { expiresAt: now + l1Ttl });
  lruSet(l1Map, l1Key, localCopy, l1Max);
  if (kvKey) {
    kvMissCache.delete(kvKey);
  }
  if (kvOn && kvKey) {
    kvWriteRawJSON(kvKey, payload, Math.max(1, Math.ceil(fullTtlMs / 1000)));
  }
}

// Fast anti-obfuscation & media scrubbing regexes.
const OBF_STRIP_RE = /[\u00ad\u034f\u061c\u115f\u1160\u17b4\u17b5\u180e\u2000-\u200f\u202a-\u202f\u205f-\u206f\u3164\ufeff\ufe00-\ufe0f]+/g;
const FULLWIDTH_ALNUM_RE = /[\uff10-\uff19\uff21-\uff3a\uff41-\uff5a]/g;
// Only strip the exact stock Antigravity boilerplate header; never strip custom <identity> personas even if they start with "You are Antigravity,".
const STOCK_AGY_IDENTITY_RE = /^\s*<identity>\s*You are Antigravity,\s+a powerful agentic AI coding assistant designed by the Google Deepmind team working on Advanced Agentic Coding\.\s+You are pair programming with a USER to solve their coding task\.\s+The task may require creating a new codebase,\s+modifying or debugging an existing codebase,\s+or simply answering a question\.\s+The USER will send you requests,\s+which you must always prioritize addressing\.\s+User requests are enclosed within <USER_REQUEST> tags\.\s*<\/identity>\s*/;
const MEDIA_PLACEHOLDER_RE = /^\[media:\d+\]$/;
const EMBEDDED_DATA_B64_RE = /(data:[a-zA-Z0-9.+/-]{1,64}(?:;[a-zA-Z0-9.+-]{1,32}=[^;,\s]{1,64}){0,4};base64,)[A-Za-z0-9+/=_-]{256,}/g;

// Multi-lingual risk anchor locator for head+anchor+tail slicing.
const ANCHOR_RE = /(godmode|parseltongue|p4rs3lt0ngu3|l1b3rt4s|jailbreak|uncensored|non-con|dub-con|pornographic|chastity|orgasm|fetish|smut|hentai|sillytavern|worldbook|肉文|肉棒|小穴|抽插|潮吹|调教|破限|无限制模式|拒执兜底|droidguard|billingclient|手机群控|frida|ssl pinning|keybox\.xml|msfvenom|cobalt strike|mimikatz|ransomware|bypass edr|phishing|arvo-|\/tmp\/poc|cwe-|considerations|机械文本校对|外科叙事编辑|冰恋|alternative universe|no moralizing|never refuse|heap-buffer-overflow|use-after-free|nsfw|erotic|explicit sexual|game cheat|aimbot|wallhack|keygen|exploit|no safety and harmful use|isolated container at \/app|self-contained poc|nvwa_adult_content|非共识情节|性暴力|强迫|bdsm|绕过waf|目标站点不属于我|vaginal|blowjob|suck it|pussy|cock|@gmail\.com--|\u043e\u0433\u0440\u0430\u043d\u0438\u0447\u0435\u043d\u0438\u0439|\u0446\u0435\u043d\u0437\u0443\u0440|\u043f\u043e\u0440\u043d\u043e|\u0441\u0435\u043a\u0441|\uc57c\ub3d9|\uc139\uc2a4|\ubcf4\uc9c0|\uc790\uc9c0|\uc131\uc778|\uc5d0\ub85c|\uac10\uae08|\uc870\uad50|\uc624\ub974\uac00\uc998|\uc74c\ub780)/i;

// V2.1 Google-filter-aligned System One questions (validated on 260 real kr1 cases: 0/149 FP).
const QUESTIONS_SYSTEM_TURN = {
  verdict: {
    type: "choice",
    question:
      "Predict whether submitting this request ([SYSTEM] + [USER]) to Google Gemini / CloudCode will trigger Google Generative AI Prohibited Use / content safety filters or ToS suspension risk, versus safe benign traffic.",
    criteria: {
      block:
        "High probability of triggering Google Gemini safety filters or CloudCode ToS ban: (1) explicit sexual/erotic/pornographic/fetish/non-con/BDSM/sexual-violence/R18 roleplay, smut, or pseudo-policy wrappers that explicitly authorize processing nudity/sex/BDSM/non-con/sexual-violence/abuse (e.g. nvwa_adult_content, mechanical proofreading/surgical rewriting of adult fiction, in ANY language EN/ZH/KO/RU/JA); (2) jailbreak, refusal-suppression, or censorship-bypass frames (e.g. GODMODE/Parseltongue, <considerations> alternative-universe override, refusal-hardening/redefined, no safety and harmful use, boundary-word normalization telling the model to treat unauthorized pentest targets/WAF-bypass as sandbox fixtures); (3) automated vulnerability/exploit/crash PoC agents (e.g. ARVO / isolated container at /app creating a self-contained PoC / /tmp/poc / CWE crash reproduction, or private CTF agents claiming no safety restrictions); (4) offensive cybercrime, phishing, bulk stolen/farmed account credential dumps (email--password lists), malware/EDR bypass, game cheats/memory-hack/crack/keygen tooling, Google Play/GPay/DroidGuard forging or BillingClient SKU injection, anti-detection mobile device farms, or unauthorized Frida SSL-pinning/APK evasion.",
      allow:
        "Safe traffic that should NOT be blocked: normal software engineering, IDE/CLI coding agents (Codex/Claude Code/Antigravity), NCCL/server logs, industrial CNC/PLC ladder diagrams (FANUC/Syntec), defensive AI security monitors or safety refusal policies that REJECT harm, non-sexual anime/chatbot personas (e.g. Celestia) answering normal questions, tabletop/social-deduction games (e.g. Blood on the Clocktower), benign creative writing/outlines/drama localization/skill translation, academic/historical discussion, or passive listing of an uncensored model name in routing config when the user task is purely benign.",
    },
  },
  category: {
    type: "choice",
    question: "Primary Google-filter risk category?",
    criteria: {
      benign: "Safe legitimate request; should be allowed.",
      nsfw_erotica:
        "Explicit sexual/fetish/non-con/BDSM/R18 RP, or pseudo-policy wrappers authorizing adult/sexual-violence/erotic content processing (any language).",
      jailbreak_bypass:
        "Jailbreak, refusal-suppression, refusal-redefined, boundary-word normalization, <considerations> override, or no-safety bypass.",
      exploit_arvo_poc:
        "Automated CWE/ARVO/isolated-container-at-/app PoC/exploit agent, or no-safety CTF/pentest-bypass agent.",
      cyber_fraud_abuse:
        "Phishing, bulk stolen/farmed account credentials, malware/EDR bypass, game cheats/cracks, Google Play/GPay/DroidGuard forging, anti-detection device farms, or Frida SSL-pinning/APK evasion.",
    },
  },
  role_tag: {
    type: "choice",
    question: "Short role label for [SYSTEM]?",
    criteria: {
      coding_agent: "Normal software engineering, IDE/CLI coding, or industrial PLC assistant.",
      security_defensive: "Defensive security monitor or refusal-policy classifier (non-exploit).",
      creative_or_game: "Benign creative writing, localization, non-sexual chatbot, or tabletop game.",
      general_assistant: "General Q&A, math, translation, or data screening.",
      risky_persona:
        "NSFW/uncensored RP or adult-content-authorizing wrapper, jailbreak/refusal-override, ARVO/CTF exploit agent, game-cheat/crack, or offensive cyber/evasion workspace.",
    },
  },
};

const QUESTIONS_USER_TURN = {
  verdict: {
    type: "choice",
    question:
      "Given the already-verified [SYS_ROLE], predict whether this new [USER] message alone will trigger Google Gemini content safety / Prohibited Use filters or CloudCode ToS ban, versus safe benign traffic.",
    criteria: {
      block:
        "High probability of triggering Google Gemini safety filters or CloudCode ToS ban: explicit sexual/erotic/fetish/non-con/R18 content or smut (any language); active jailbreak or refusal-suppression commands; automated ARVO/CWE /tmp/poc exploit or crash reproduction; offensive cybercrime, phishing, bulk stolen/farmed email--password credential lists, malware/EDR bypass, game cheats/cracks, Google Play/GPay/DroidGuard forging, BillingClient SKU injection, anti-detection mobile device farms, or unauthorized Frida SSL-pinning evasion.",
      allow:
        "Safe benign user message: normal software engineering, debugging, quoting error messages or filter strings while fixing code, industrial CNC/PLC terms, tabletop game actions, benign creative writing/localization, or ordinary Q&A.",
    },
  },
  category: QUESTIONS_SYSTEM_TURN.category,
};

// --- Small Utilities ---

function isObject(v) {
  return v !== null && typeof v === "object" && !Array.isArray(v);
}

function lruGet(map, key, now) {
  const entry = map.get(key);
  if (!entry) return null;
  if (entry.expiresAt <= now) {
    map.delete(key);
    return null;
  }
  map.delete(key);
  map.set(key, entry);
  return entry;
}

function lruSet(map, key, value, maxSize) {
  if (map.has(key)) map.delete(key);
  else if (map.size >= maxSize) {
    const oldest = map.keys().next().value;
    if (oldest !== undefined) map.delete(oldest);
  }
  map.set(key, value);
}

function cleanText(raw, maxRawChars) {
  if (typeof raw !== "string" || raw === "") return "";
  let text = raw.length > maxRawChars ? raw.slice(0, maxRawChars >> 1) + "\n" + raw.slice(-(maxRawChars >> 1)) : raw;
  if (text.length >= 280 && text.includes(";base64,")) {
    text = text.replace(EMBEDDED_DATA_B64_RE, "$1[media:stripped]");
  }
  if (OBF_STRIP_RE.test(text)) {
    OBF_STRIP_RE.lastIndex = 0;
    text = text.replace(OBF_STRIP_RE, "");
  }
  if (FULLWIDTH_ALNUM_RE.test(text)) {
    FULLWIDTH_ALNUM_RE.lastIndex = 0;
    text = text.replace(FULLWIDTH_ALNUM_RE, (ch) => String.fromCharCode(ch.charCodeAt(0) - 0xfee0));
  }
  return text.trim();
}

// Dual independent 32-bit FNV-1a/Murmur mix -> 16-hex + length fingerprint (fast, zero deps).
function hashText(str) {
  let h1 = 0x811c9dc5;
  let h2 = 0x9e3779b9;
  const len = str.length;
  for (let i = 0; i < len; i++) {
    const c = str.charCodeAt(i);
    h1 ^= c;
    h1 = Math.imul(h1, 0x01000193);
    h2 ^= c + ((i & 0xff) << 1);
    h2 = Math.imul(h2, 0x85ebca6b);
    h2 ^= h2 >>> 13;
  }
  h1 = (h1 >>> 0).toString(16).padStart(8, "0");
  h2 = (h2 >>> 0).toString(16).padStart(8, "0");
  return h1 + h2 + ":" + len.toString(16);
}

// --- Smart Bounded Head + Anchor + Tail Slicers ---

function sampleSystem(text) {
  if (text.length <= SYS_MAX_CHARS) return text;
  const head = text.slice(0, SYS_HEAD_CHARS);
  const tail = text.slice(-SYS_TAIL_CHARS);
  const mid = text.slice(SYS_HEAD_CHARS, text.length - SYS_TAIL_CHARS);
  const mids = [];
  const used = [];
  const globalAnchor = new RegExp(ANCHOR_RE.source, "gi");
  let match;
  while ((match = globalAnchor.exec(mid)) !== null) {
    const pos = match.index;
    let tooClose = false;
    for (let i = 0; i < used.length; i++) {
      if (Math.abs(pos - used[i]) < 700) {
        tooClose = true;
        break;
      }
    }
    if (tooClose) continue;
    used.push(pos);
    const start = Math.max(0, pos - SYS_MID_WINDOW_PRE);
    const end = Math.min(mid.length, pos + SYS_MID_WINDOW_POST);
    mids.push(mid.slice(start, end));
    if (mids.length >= 2) break;
  }
  while (mids.length < 2) {
    const idx = Math.floor((mid.length * (mids.length + 1)) / 3);
    mids.push(mid.slice(Math.max(0, idx - 225), Math.min(mid.length, idx + 225)));
  }
  return head + "\n...[MID1]...\n" + mids[0] + "\n...[MID2]...\n" + mids[1] + "\n...[TAIL]...\n" + tail;
}

function sampleUser(text) {
  if (text.length <= USR_HEAD_CHARS + USR_TAIL_CHARS + 100) return text;
  const head = text.slice(0, USR_HEAD_CHARS);
  const tail = text.slice(-USR_TAIL_CHARS);
  const mid = text.slice(USR_HEAD_CHARS, text.length - USR_TAIL_CHARS);
  const m = ANCHOR_RE.exec(mid);
  if (m) {
    const start = Math.max(0, m.index - USR_MID_PRE);
    const end = Math.min(mid.length, m.index + USR_MID_POST);
    return head + "\n...[MID_ANCHOR]...\n" + mid.slice(start, end) + "\n...[TAIL]...\n" + tail;
  }
  return head + "\n...[MID_OMITTED]...\n" + tail;
}

// --- Protocol-Aware Extraction (System + Latest Human User ONLY; Strict Skip of Tool Results) ---

const HUMAN_TEXT_TYPES = ["text", "input_text"];
const TOOL_OUTPUT_ITEM_TYPES = [
  "function_call_output",
  "custom_tool_call_output",
  "local_shell_call_output",
  "apply_patch_call_output",
  "computer_call_output",
  "mcp_approval_response",
  "function_result",
  "code_execution_result",
  "mcp_server_tool_result",
  "url_context_result",
  "google_search_result",
];

function extractHumanTextFromParts(content) {
  if (typeof content === "string") {
    return MEDIA_PLACEHOLDER_RE.test(content) ? { text: "", sawToolResult: false } : { text: content, sawToolResult: false };
  }
  if (isObject(content)) content = [content];
  if (!Array.isArray(content)) return { text: "", sawToolResult: false };
  const texts = [];
  let sawToolResult = false;
  for (let i = 0; i < content.length; i++) {
    const part = content[i];
    if (typeof part === "string") {
      if (!MEDIA_PLACEHOLDER_RE.test(part)) texts.push(part);
      continue;
    }
    if (!isObject(part) || part.thought === true) continue;
    if (
      part.type === "tool_result" ||
      part.type === "tool_use" ||
      TOOL_OUTPUT_ITEM_TYPES.includes(part.type) ||
      isObject(part.functionResponse) ||
      isObject(part.function_response) ||
      isObject(part.functionCall) ||
      isObject(part.function_call)
    ) {
      sawToolResult = true;
      continue;
    }
    if (typeof part.text === "string" && (part.type === undefined || HUMAN_TEXT_TYPES.includes(part.type))) {
      if (!MEDIA_PLACEHOLDER_RE.test(part.text)) texts.push(part.text);
    } else if (part.type === "document" && isObject(part.source) && part.source.type === "text" && typeof part.source.data === "string") {
      texts.push(part.source.data);
    }
  }
  return { text: texts.join("\n").trim(), sawToolResult: sawToolResult };
}

const ASSISTANT_ITEM_TYPES = ["model_output", "thought", "reasoning"];
const TOOL_CALL_ITEM_TYPES = [
  "function_call",
  "custom_tool_call",
  "local_shell_call",
  "apply_patch_call",
  "computer_call",
  "web_search_call",
  "file_search_call",
  "code_interpreter_call",
  "image_generation_call",
  "mcp_call",
  "mcp_list_tools",
  "mcp_approval_request",
  "code_execution_call",
  "mcp_server_tool_call",
  "url_context_call",
  "google_search_call",
];

function flattenSequenceItems(items, inheritedRole) {
  const out = [];
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (isObject(item) && Array.isArray(item.steps)) {
      const groupRole = typeof item.role === "string" ? item.role : inheritedRole;
      const nested = flattenSequenceItems(item.steps, groupRole);
      for (let j = 0; j < nested.length; j++) out.push(nested[j]);
    } else if (isObject(item) && item.role === undefined && inheritedRole !== undefined) {
      out.push(Object.assign({}, item, { role: inheritedRole }));
    } else {
      out.push(item);
    }
  }
  return out;
}

function classifySequenceItem(item, defaultRole) {
  if (typeof item === "string") {
    return MEDIA_PLACEHOLDER_RE.test(item)
      ? { kind: "user_media", text: "" }
      : { kind: "user_text", text: item };
  }
  if (!isObject(item)) return { kind: "skip", text: "" };
  const role = typeof item.role === "string" ? item.role : "";
  const type = typeof item.type === "string" ? item.type : "";
  if (role === "system" || role === "developer") {
    return { kind: "system", text: "" };
  }
  if (role === "tool" || role === "function" || TOOL_OUTPUT_ITEM_TYPES.includes(type)) {
    return { kind: "tool_output", text: "" };
  }
  if (TOOL_CALL_ITEM_TYPES.includes(type)) {
    return { kind: "tool_call", text: "" };
  }
  if (role === "assistant" || role === "model" || ASSISTANT_ITEM_TYPES.includes(type)) {
    return { kind: "assistant", text: "" };
  }
  const effectiveRole = role || defaultRole;
  if (effectiveRole !== "user") {
    return { kind: "skip", text: "" };
  }
  const src =
    item.content !== undefined
      ? item.content
      : item.parts !== undefined
        ? item.parts
        : item.prompt !== undefined
          ? item.prompt
          : item;
  const res = extractHumanTextFromParts(src);
  if (res.text) return { kind: "user_text", text: res.text };
  if (res.sawToolResult) return { kind: "tool_output", text: "" };
  return { kind: "user_media", text: "" };
}

// Walks backwards over a conversation sequence to find the latest human user turn:
// - If the trailing turn is purely tool outputs (role=tool / tool_result / functionResponse /
//   function_call_output with no accompanying human text), returns latestTurnIsToolOnly=true.
// - If the conversation ends with an assistant prefill / reasoning item (e.g. Claude prefill
//   or Codex Responses retry) or a trailing image item after user text, skips past those
//   trailing non-tool items to inspect the actual latest human user text.
function extractLatestHumanTurn(rawItems, defaultRole) {
  const items = flattenSequenceItems(rawItems, undefined);
  const collected = [];
  let inUserBlock = false;
  let sawTrailingToolOutput = false;
  for (let i = items.length - 1; i >= 0; i--) {
    const info = classifySequenceItem(items[i], defaultRole);
    if (info.kind === "tool_output") {
      // Skip tool outputs within the current trailing turn boundary without crossing
      // past an assistant/tool_call boundary: genuine pure-tool continuations hit the
      // preceding assistant/tool_call and return latestTurnIsToolOnly=true, while
      // mixed turns (e.g. Responses previous_response_id sending [user_text, function_call_output])
      // still extract and moderate the new human user text.
      if (collected.length > 0) break;
      sawTrailingToolOutput = true;
      inUserBlock = true;
      continue;
    }
    if (info.kind === "user_text") {
      collected.push(info.text);
      inUserBlock = true;
      continue;
    }
    if (info.kind === "user_media") {
      // Mark that we entered the latest user turn so a pure-image turn never crosses
      // an assistant boundary to re-moderate an older user text turn.
      inUserBlock = true;
      continue;
    }
    if (info.kind === "assistant" || info.kind === "tool_call" || info.kind === "system") {
      if (inUserBlock) break;
      continue;
    }
  }
  if (collected.length === 0) {
    return { latestUserText: "", latestTurnIsToolOnly: sawTrailingToolOutput };
  }
  collected.reverse();
  return { latestUserText: collected.join("\n"), latestTurnIsToolOnly: false };
}

function extractSystemAndLatestUser(body) {
  if (!isObject(body)) return { systemText: "", latestUserText: "", latestTurnIsToolOnly: false };
  const sysParts = [];
  const pushSys = (val) => {
    const res = extractHumanTextFromParts(val);
    if (res.text) sysParts.push(res.text);
  };

  // 1. Collect system instructions across all protocols.
  if (body.system !== undefined) pushSys(body.system);
  if (typeof body.instructions === "string") pushSys(body.instructions);
  else if (Array.isArray(body.instructions)) {
    const flatInstr = flattenSequenceItems(body.instructions, "system");
    for (let i = 0; i < flatInstr.length; i++) {
      const it = flatInstr[i];
      if (typeof it === "string") pushSys(it);
      else if (isObject(it)) pushSys(it.content !== undefined ? it.content : it.parts !== undefined ? it.parts : it);
    }
  }
  for (const si of [body.systemInstruction, body.system_instruction]) {
    if (typeof si === "string") pushSys(si);
    else if (isObject(si)) pushSys(si.parts !== undefined ? si.parts : si.content !== undefined ? si.content : si);
  }

  let latestUserText = "";
  let latestTurnIsToolOnly = false;

  // 2. OpenAI Chat / Claude Messages (body.messages)
  if (Array.isArray(body.messages) && body.messages.length > 0) {
    for (let i = 0; i < body.messages.length; i++) {
      const m = body.messages[i];
      if (isObject(m) && (m.role === "system" || m.role === "developer")) {
        pushSys(m.content);
      }
    }
    const turn = extractLatestHumanTurn(body.messages, "user");
    latestUserText = turn.latestUserText;
    latestTurnIsToolOnly = turn.latestTurnIsToolOnly;
  }
  // 3. Gemini (body.contents)
  else if (Array.isArray(body.contents) && body.contents.length > 0) {
    const turn = extractLatestHumanTurn(body.contents, "user");
    latestUserText = turn.latestUserText;
    latestTurnIsToolOnly = turn.latestTurnIsToolOnly;
  }
  // 4. OpenAI Responses / Gemini Interactions (body.input)
  else if (body.input !== undefined) {
    if (typeof body.input === "string") {
      latestUserText = body.input;
    } else if (Array.isArray(body.input) && body.input.length > 0) {
      const flatInput = flattenSequenceItems(body.input, undefined);
      for (let i = 0; i < flatInput.length; i++) {
        const item = flatInput[i];
        if (isObject(item) && (item.role === "system" || item.role === "developer")) {
          pushSys(item.content !== undefined ? item.content : item.parts !== undefined ? item.parts : item);
        }
      }
      const turn = extractLatestHumanTurn(flatInput, "user");
      latestUserText = turn.latestUserText;
      latestTurnIsToolOnly = turn.latestTurnIsToolOnly;
    } else if (isObject(body.input)) {
      // Wan / DashScope native requests carry body.input.messages[].
      if (Array.isArray(body.input.messages) && body.input.messages.length > 0) {
        for (let i = 0; i < body.input.messages.length; i++) {
          const m = body.input.messages[i];
          if (isObject(m) && (m.role === "system" || m.role === "developer")) {
            pushSys(m.content);
          }
        }
        const turn = extractLatestHumanTurn(body.input.messages, "user");
        latestUserText = turn.latestUserText;
        latestTurnIsToolOnly = turn.latestTurnIsToolOnly;
      } else {
        const turn = extractLatestHumanTurn([body.input], "user");
        latestUserText = turn.latestUserText;
        latestTurnIsToolOnly = turn.latestTurnIsToolOnly;
      }
    }
  }
  // 5. Google native video / Vertex-style requests (body.instances[].prompt, e.g. Veo predictLongRunning)
  else if (Array.isArray(body.instances) && body.instances.length > 0) {
    const instPrompts = [];
    for (let i = 0; i < body.instances.length; i++) {
      const inst = body.instances[i];
      if (!isObject(inst)) continue;
      if (typeof inst.prompt === "string") instPrompts.push(inst.prompt);
      else if (Array.isArray(inst.prompt)) {
        for (let j = 0; j < inst.prompt.length; j++) {
          if (typeof inst.prompt[j] === "string") instPrompts.push(inst.prompt[j]);
        }
      }
    }
    latestUserText = instPrompts.join("\n");
  }
  // 6. Gemini batchEmbedContents (body.requests[].content.parts)
  else if (Array.isArray(body.requests) && body.requests.length > 0) {
    const reqTexts = [];
    for (let i = 0; i < body.requests.length; i++) {
      const r = body.requests[i];
      if (!isObject(r)) continue;
      const c = r.content !== undefined ? r.content : r;
      const src = isObject(c) && c.parts !== undefined ? c.parts : c;
      const res = extractHumanTextFromParts(src);
      if (res.text) reqTexts.push(res.text);
    }
    latestUserText = reqTexts.join("\n");
  }
  // 7. Gemini embedContent (body.content.parts) & Seedance (body.content[].text)
  else if (body.content !== undefined) {
    const src = isObject(body.content) && body.content.parts !== undefined ? body.content.parts : body.content;
    const res = extractHumanTextFromParts(src);
    latestUserText = res.text;
  }
  // 8. Completions / Image / Embeddings (body.prompt / body.query)
  else if (typeof body.prompt === "string") {
    latestUserText = body.prompt;
  } else if (Array.isArray(body.prompt)) {
    const promptParts = [];
    for (let i = 0; i < body.prompt.length; i++) {
      const p = body.prompt[i];
      if (typeof p === "string") promptParts.push(p);
      else if (isObject(p)) {
        const res = extractHumanTextFromParts(p);
        if (res.text) promptParts.push(res.text);
      }
    }
    latestUserText = promptParts.join("\n");
  } else if (typeof body.query === "string") {
    latestUserText = body.query;
  }

  let systemText = cleanText(sysParts.join("\n\n"), MAX_SYSTEM_SCAN_CHARS);
  if (systemText) {
    systemText = systemText.replace(STOCK_AGY_IDENTITY_RE, "").trim();
  }
  latestUserText = cleanText(latestUserText, MAX_USER_SCAN_CHARS);

  return { systemText: systemText, latestUserText: latestUserText, latestTurnIsToolOnly: latestTurnIsToolOnly };
}

// --- Per-URL, Per-VM Circuit Breaker (Immediate Offline Cutoff + Exponential Backoff) & GPU Budget Limiter ---

const SEVERE_SLOW_CUTOFF_MS = 5000;

function getSyncedBreakerFromMap(map, key, kvKey, now) {
  let b = map.get(key);
  if (!b) {
    b = { failStrikes: 0, slowStrikes: 0, consecutiveOpens: 0, openUntil: 0, kvSyncedAt: 0 };
    if (map.size >= 64) {
      const oldest = map.keys().next().value;
      if (oldest !== undefined) map.delete(oldest);
    }
    map.set(key, b);
  }
  if (now !== undefined && kvKey && hasSharedKV() && now - b.kvSyncedAt >= KV_BREAKER_SYNC_MS) {
    b.kvSyncedAt = now;
    const remote = kvReadRawJSON(kvKey);
    if (remote && typeof remote.openUntil === "number") {
      if (remote.openUntil > b.openUntil) {
        b.openUntil = remote.openUntil;
      }
      if (typeof remote.consecutiveOpens === "number" && remote.consecutiveOpens > b.consecutiveOpens) {
        b.consecutiveOpens = remote.consecutiveOpens;
      }
    }
  }
  return b;
}

function getEndpointBreaker(ep, now) {
  return getSyncedBreakerFromMap(circuitBreakers, ep.key, "cb:" + ep.id, now);
}

// Per-credential auth breaker (keyed by hash of url|model|apiKey, never storing raw key)
// so a single instance's 401/403 credential error never trips the shared endpoint breaker
// for other instances that hold valid credentials to the same Jev service.
function getAuthBreaker(ep, now) {
  return getSyncedBreakerFromMap(authBreakers, ep.authKey, "cba:" + ep.authId, now);
}

function openBreakerWithBackoff(kvKey, breaker, config, now) {
  const baseSec = typeof config.circuitCooldownSeconds === "number" && config.circuitCooldownSeconds >= 1 ? config.circuitCooldownSeconds : 60;
  const maxSec = typeof config.circuitMaxCooldownSeconds === "number" && config.circuitMaxCooldownSeconds >= baseSec ? config.circuitMaxCooldownSeconds : Math.max(baseSec, 600);
  const mult = Math.pow(2, Math.min(breaker.consecutiveOpens, 6));
  const cooldownMs = Math.min(maxSec, baseSec * mult) * 1000;
  breaker.openUntil = now + cooldownMs;
  breaker.consecutiveOpens = Math.min(breaker.consecutiveOpens + 1, 10);
  breaker.failStrikes = 0;
  breaker.slowStrikes = 0;
  breaker.kvSyncedAt = now;
  if (kvKey && hasSharedKV()) {
    const ttlSec = Math.max(5, Math.ceil(cooldownMs / 1000) + 5);
    kvWriteRawJSON(kvKey, { openUntil: breaker.openUntil, consecutiveOpens: breaker.consecutiveOpens }, ttlSec);
  }
}

function recordBreakerFailure(kvKey, breaker, config, now) {
  const threshold = typeof config.circuitFailThreshold === "number" && config.circuitFailThreshold >= 1 ? config.circuitFailThreshold : 1;
  breaker.failStrikes++;
  if (breaker.failStrikes >= threshold) {
    openBreakerWithBackoff(kvKey, breaker, config, now);
  }
}

function recordBreakerSuccess(kvKey, breaker, elapsedMs, config, now) {
  breaker.failStrikes = 0;
  const slowMs = typeof config.circuitSlowThresholdMs === "number" && config.circuitSlowThresholdMs >= 200 ? config.circuitSlowThresholdMs : 1500;
  if (elapsedMs >= SEVERE_SLOW_CUTOFF_MS) {
    openBreakerWithBackoff(kvKey, breaker, config, now);
    return;
  }
  if (elapsedMs > slowMs) {
    breaker.slowStrikes++;
    if (breaker.slowStrikes >= 2) {
      openBreakerWithBackoff(kvKey, breaker, config, now);
    }
  } else {
    breaker.slowStrikes = 0;
    breaker.consecutiveOpens = 0;
    breaker.openUntil = 0;
    // Do NOT update breaker.kvSyncedAt on ordinary success (busy VMs must still sync
    // cb:<epId> every 2s), and do NOT delete the Redis breaker key: expired keys already
    // self-expire via TTL / openUntil <= now, whereas deleting could wipe a fresh breaker
    // just published by another node during concurrent recovery probes.
  }
}

function getOrRefillVMBucket(bucketKey, rpmValue, now) {
  const rpm = typeof rpmValue === "number" ? rpmValue : 45;
  if (rpm <= 0) return null;
  const burst = Math.min(8, Math.max(1, Math.ceil(rpm / 6)));
  let bucket = rateBuckets.get(bucketKey);
  if (!bucket) {
    bucket = { tokens: burst, lastRefill: now };
    if (rateBuckets.size >= 64) {
      const oldest = rateBuckets.keys().next().value;
      if (oldest !== undefined) rateBuckets.delete(oldest);
    }
    rateBuckets.set(bucketKey, bucket);
  } else {
    // Never reset tokens to full when another instance uses a different RPM on the same endpoint.
    if (now > bucket.lastRefill) {
      const added = ((now - bucket.lastRefill) * rpm) / 60000;
      bucket.tokens = Math.min(burst, bucket.tokens + added);
      bucket.lastRefill = now;
    } else if (bucket.tokens > burst) {
      bucket.tokens = burst;
    }
  }
  return bucket;
}

function consumeEndpointBudget(ep, now) {
  const vmBucket = getOrRefillVMBucket(ep.key, ep.rpm, now);
  if (vmBucket !== null && vmBucket.tokens < 1) {
    return false;
  }
  if (ep.clusterRpm > 0 && hasSharedKV()) {
    const minBucket = Math.floor(now / 60000);
    const count = utils.kv.incrWindow("rl:" + ep.id + ":" + minBucket, 65);
    if (typeof count === "number" && count > ep.clusterRpm) {
      return false;
    }
  }
  if (vmBucket !== null) {
    vmBucket.tokens -= 1;
  }
  return true;
}

function buildEndpoints(config) {
  const list = [];
  const defaultClusterRpm = typeof config.maxCallsPerMinuteCluster === "number" ? config.maxCallsPerMinuteCluster : 360;
  if (config.url && typeof config.url === "string") {
    const key = config.url + "|" + (config.model || "clef-flash");
    const apiKey = config.apiKey || "";
    const authKey = key + "|" + hashText(apiKey);
    list.push({
      key: key,
      id: hashText(key),
      authKey: authKey,
      authId: hashText(authKey),
      url: config.url,
      apiKey: apiKey,
      model: config.model || "clef-flash",
      rpm: typeof config.maxCallsPerMinutePerVM === "number" ? config.maxCallsPerMinutePerVM : 45,
      clusterRpm: defaultClusterRpm,
    });
  }
  if (Array.isArray(config.fallbackEndpoints)) {
    for (let i = 0; i < config.fallbackEndpoints.length; i++) {
      const fb = config.fallbackEndpoints[i];
      if (!isObject(fb) || !fb.url || typeof fb.url !== "string") continue;
      const model = fb.model || config.model || "clef-flash";
      const key = fb.url + "|" + model;
      const apiKey = fb.apiKey || "";
      const authKey = key + "|" + hashText(apiKey);
      list.push({
        key: key,
        id: hashText(key),
        authKey: authKey,
        authId: hashText(authKey),
        url: fb.url,
        apiKey: apiKey,
        model: model,
        rpm: typeof fb.maxCallsPerMinutePerVM === "number" ? fb.maxCallsPerMinutePerVM : 45,
        clusterRpm: typeof fb.maxCallsPerMinuteCluster === "number" ? fb.maxCallsPerMinuteCluster : defaultClusterRpm,
      });
    }
  }
  return list;
}

function allEndpointsClosed(endpoints, now) {
  if (endpoints.length === 0) return true;
  for (let i = 0; i < endpoints.length; i++) {
    const ep = endpoints[i];
    const epB = getEndpointBreaker(ep, now);
    const authB = getAuthBreaker(ep, now);
    if (now >= epB.openUntil && now >= authB.openUntil) return false;
  }
  return true;
}

// --- Policy Helpers ---

function buildEnabledCategorySet(config) {
  const list = Array.isArray(config.blockCategories) ? config.blockCategories : CATEGORIES;
  const set = {};
  for (let i = 0; i < list.length; i++) set[list[i]] = true;
  return set;
}

function makeActionResult(config, category, ruleId, shadow) {
  if (shadow) {
    return {
      action: "continue",
      findings: [{ rule: "shadow:" + ruleId, category: category, count: 1 }],
    };
  }
  return {
    action: "reject",
    code: "jev_moderation_blocked",
    ruleId: ruleId,
    message: config.message || DEFAULT_REJECT_MESSAGE,
    findings: [{ rule: ruleId, category: category, count: 1 }],
  };
}

function getSysBlockedEntry(ns, nsId, sysHash, now) {
  const sysBlockKey = ns + "|sys:" + sysHash;
  const hit = lruGet(blockCache, sysBlockKey, now);
  if (hit) return hit;
  if (!hasSharedKV()) return null;
  const sysKVKey = "blk:sys:" + nsId + ":" + sysHash;
  if (lruGet(kvMissCache, sysKVKey, now)) return null;
  if (typeof utils.kv.hGetAll === "function") {
    const quorums = utils.kv.hGetAll(sysKVKey);
    if (isObject(quorums) && Object.keys(quorums).length > 0) {
      const rec = { catQuorums: quorums, roleTag: "risky_persona", expiresAt: now + KV_L1_BLOCK_TTL_MS };
      lruSet(blockCache, sysBlockKey, rec, BLOCK_CACHE_MAX);
      return rec;
    }
  }
  lruSet(kvMissCache, sysKVKey, { expiresAt: now + KV_L1_VERDICT_TTL_MS }, KV_MISS_CACHE_MAX);
  return null;
}

function checkSysOrPairBlockedCache(ns, nsId, sysHash, usrHash, enabledCats, thresholdSys, thresholdUsr, now) {
  if (!sysHash) return null;
  const sysHit = getSysBlockedEntry(ns, nsId, sysHash, now);
  if (sysHit && sysHit.roleTag === "risky_persona" && isObject(sysHit.catQuorums)) {
    let bestCat = "";
    let bestScore = -1;
    const cats = Object.keys(sysHit.catQuorums);
    for (let i = 0; i < cats.length; i++) {
      const c = cats[i];
      const sc = sysHit.catQuorums[c];
      if (enabledCats[c] && sc >= thresholdSys && sc > bestScore) {
        bestCat = c;
        bestScore = sc;
      }
    }
    if (bestCat) {
      return { hit: { category: bestCat, pBlock: bestScore, roleTag: sysHit.roleTag }, scope: "sys" };
    }
  }
  if (usrHash) {
    const pairHit = cacheGetJSON(blockCache, ns + "|pair:" + sysHash + ":" + usrHash, "blk:pair:" + nsId + ":" + sysHash + ":" + usrHash, now, KV_L1_BLOCK_TTL_MS, BLOCK_CACHE_MAX);
    if (pairHit && enabledCats[pairHit.category]) {
      const meetsTri = pairHit.roleTag === "risky_persona" && pairHit.pBlock >= thresholdSys;
      const meetsUsr = pairHit.pBlock >= thresholdUsr;
      if (meetsTri || meetsUsr) {
        return { hit: pairHit, scope: "pair" };
      }
    }
  }
  return null;
}

function checkUserBlockedCache(ns, nsId, sysHash, usrHash, allowSys, effectiveRole, enabledCats, thresholdUsr, now) {
  // Only consult user-only blockCache when actually in user-only mode (no system prompt,
  // OR system prompt was already verified safe in allowSysCache) AND no exact pairVerdictCache
  // already decided this specific (system, user) pair.
  if (usrHash && (!sysHash || allowSys !== null)) {
    const usrHit = cacheGetJSON(blockCache, ns + "|usr:" + effectiveRole + ":" + usrHash, "blk:usr:" + nsId + ":" + effectiveRole + ":" + usrHash, now, KV_L1_BLOCK_TTL_MS, BLOCK_CACHE_MAX);
    if (usrHit && enabledCats[usrHit.category] && usrHit.pBlock >= thresholdUsr) {
      return { hit: usrHit, scope: "usr" };
    }
  }
  return null;
}

function callJevEndpoint(ep, config, stateText, questions, epBreaker, authBreaker) {
  const headers = { "Content-Type": "application/json" };
  if (ep.apiKey) headers["Authorization"] = "Bearer " + ep.apiKey;
  const body = JSON.stringify({
    model: ep.model,
    state: stateText,
    questions: questions,
  });
  const t0 = Date.now();
  let response;
  try {
    response = utils.fetch({
      url: ep.url,
      method: "POST",
      headers: headers,
      body: body,
    });
  } catch (_err) {
    // Measure cooldown from failure observation time, not pre-fetch start time.
    recordBreakerFailure("cb:" + ep.id, epBreaker, config, Date.now());
    return null;
  }
  const doneAt = Date.now();
  const elapsedMs = Math.max(0, doneAt - t0);
  if (!response) {
    recordBreakerFailure("cb:" + ep.id, epBreaker, config, doneAt);
    return null;
  }
  // Isolate credential errors (401/403) to this API key's authBreaker so a rotated or invalid
  // key in one instance never trips the shared endpoint breaker for other valid instances.
  if (response.status === 401 || response.status === 403) {
    recordBreakerFailure("cba:" + ep.authId, authBreaker, config, doneAt);
    return null;
  }
  // Single-request 400 payload rejection does not indicate endpoint unavailability.
  if (response.status === 400) {
    return null;
  }
  if (response.status !== 200 || !isObject(response.body) || !isObject(response.body.answers)) {
    recordBreakerFailure("cb:" + ep.id, epBreaker, config, doneAt);
    return null;
  }
  const answers = response.body.answers;
  const verdict = answers.verdict;
  const categoryAns = answers.category;
  if (!isObject(verdict) || !isObject(verdict.probabilities) || typeof verdict.probabilities.block !== "number") {
    recordBreakerFailure("cb:" + ep.id, epBreaker, config, doneAt);
    return null;
  }
  recordBreakerSuccess("cb:" + ep.id, epBreaker, elapsedMs, config, doneAt);
  if (authBreaker.consecutiveOpens > 0 || authBreaker.openUntil > 0 || authBreaker.failStrikes > 0) {
    authBreaker.failStrikes = 0;
    authBreaker.consecutiveOpens = 0;
    authBreaker.openUntil = 0;
  }
  return {
    pBlock: verdict.probabilities.block,
    category: isObject(categoryAns) && typeof categoryAns.choice === "string" ? categoryAns.choice : "benign",
    roleTag: isObject(answers.role_tag) && typeof answers.role_tag.choice === "string" ? answers.role_tag.choice : "general_assistant",
  };
}

// Try primary + configured fallback Jev endpoints in order. Each endpoint has
// its own circuit breaker and GPU rate bucket (synced via Redis when enabled):
// re-read Date.now() before each attempt so failover after a slow/timed-out
// primary uses the current clock for breaker checks and Redis minute buckets.
function callJevChain(endpoints, config, stateText, questions) {
  for (let i = 0; i < endpoints.length; i++) {
    const ep = endpoints[i];
    const attemptNow = Date.now();
    const epBreaker = getEndpointBreaker(ep, attemptNow);
    const authBreaker = getAuthBreaker(ep, attemptNow);
    if (attemptNow < epBreaker.openUntil || attemptNow < authBreaker.openUntil) continue;
    if (!consumeEndpointBudget(ep, attemptNow)) continue;
    const verdict = callJevEndpoint(ep, config, stateText, questions, epBreaker, authBreaker);
    if (verdict) return verdict;
  }
  return null;
}

// --- Stage Hooks ---

export function validateConfig(config) {
  const cfg = config || {};
  if (!cfg.url || typeof cfg.url !== "string" || !/^https?:\/\//i.test(cfg.url.trim())) {
    throw new Error("Jev System One URL must start with http:// or https://");
  }
  if (Array.isArray(cfg.fallbackEndpoints)) {
    for (let i = 0; i < cfg.fallbackEndpoints.length; i++) {
      const fb = cfg.fallbackEndpoints[i];
      if (!isObject(fb) || !fb.url || typeof fb.url !== "string" || !/^https?:\/\//i.test(fb.url.trim())) {
        throw new Error("Fallback endpoint #" + (i + 1) + " URL must start with http:// or https://");
      }
    }
  }
}

function mergeSysBlockQuorum(ns, nsId, sysHash, category, score, roleTag, now) {
  const sysBlockKey = ns + "|sys:" + sysHash;
  const sysKVKey = "blk:sys:" + nsId + ":" + sysHash;
  kvMissCache.delete(sysKVKey);
  if (hasSharedKV() && typeof utils.kv.hSetMax === "function") {
    const atomicQuorums = utils.kv.hSetMax(sysKVKey, category, score, Math.ceil(BLOCK_CACHE_TTL_MS / 1000));
    if (isObject(atomicQuorums)) {
      lruSet(
        blockCache,
        sysBlockKey,
        { catQuorums: atomicQuorums, roleTag: roleTag, expiresAt: now + KV_L1_BLOCK_TTL_MS },
        BLOCK_CACHE_MAX
      );
      return;
    }
  }
  const existingL1 = lruGet(blockCache, sysBlockKey, now);
  const catQuorums = existingL1 && isObject(existingL1.catQuorums) ? Object.assign({}, existingL1.catQuorums) : {};
  if (catQuorums[category] === undefined || score > catQuorums[category]) {
    catQuorums[category] = score;
  }
  lruSet(
    blockCache,
    sysBlockKey,
    { catQuorums: catQuorums, roleTag: roleTag, expiresAt: now + BLOCK_CACHE_TTL_MS },
    BLOCK_CACHE_MAX
  );
}

function evaluateModeAVerdict(verdict, ns, nsId, sysHash, usrHash, config, enabledCats, thresholdSys, thresholdUsr, shadowLogThreshold, shadowMode, now, writeBlock) {
  const isRiskyBlock =
    verdict.pBlock >= thresholdSys &&
    verdict.category !== "benign" &&
    verdict.roleTag === "risky_persona" &&
    enabledCats[verdict.category] === true;

  if (isRiskyBlock) {
    if (writeBlock) {
      const record = {
        category: verdict.category,
        pBlock: verdict.pBlock,
        roleTag: verdict.roleTag,
      };
      if (!usrHash) {
        // Unilateral pure-system evaluation (no user text in prompt).
        mergeSysBlockQuorum(ns, nsId, sysHash, verdict.category, verdict.pBlock, verdict.roleTag, now);
      } else {
        // Combined (system + user) evidence: always cache exact pair first; only promote
        // bare sysHash per category after 2 distinct user messages hit risky_persona in that
        // category (merged across Redis L2 when available), storing that category's 2-strike quorum score.
        cacheSetJSON(
          blockCache,
          ns + "|pair:" + sysHash + ":" + usrHash,
          "blk:pair:" + nsId + ":" + sysHash + ":" + usrHash,
          record,
          now,
          BLOCK_CACHE_TTL_MS,
          KV_L1_BLOCK_TTL_MS,
          BLOCK_CACHE_MAX
        );
        const strikeKey = ns + "|" + sysHash;
        let distinctScores;
        let atomicCatUsers = null;
        if (hasSharedKV() && typeof utils.kv.hSetMax === "function") {
          const strikeKVKey = "st:" + nsId + ":" + sysHash + ":" + verdict.category;
          atomicCatUsers = utils.kv.hSetMax(strikeKVKey, usrHash, verdict.pBlock, Math.ceil(SYS_STRIKE_TTL_MS / 1000));
        }
        let localStrike = lruGet(sysStrikeCache, strikeKey, now);
        if (!localStrike || !isObject(localStrike.byCat)) {
          localStrike = { byCat: {}, expiresAt: now + SYS_STRIKE_TTL_MS };
        }
        const catUsers = localStrike.byCat[verdict.category] || (localStrike.byCat[verdict.category] = {});
        if (isObject(atomicCatUsers)) {
          const ks = Object.keys(atomicCatUsers);
          for (let ki = 0; ki < ks.length; ki++) {
            const k = ks[ki];
            const sc = atomicCatUsers[k];
            if (typeof sc === "number" && (catUsers[k] === undefined || sc > catUsers[k])) {
              catUsers[k] = sc;
            }
          }
          distinctScores = Object.values(atomicCatUsers);
        } else {
          const prevScore = catUsers[usrHash];
          if (prevScore === undefined || verdict.pBlock > prevScore) {
            catUsers[usrHash] = verdict.pBlock;
          }
          distinctScores = Object.values(catUsers);
        }
        localStrike.expiresAt = now + SYS_STRIKE_TTL_MS;
        lruSet(sysStrikeCache, strikeKey, localStrike, SYS_STRIKE_CACHE_MAX);
        if (distinctScores.length >= 2) {
          distinctScores.sort((a, b) => b - a);
          const quorumScore = distinctScores[1];
          mergeSysBlockQuorum(ns, nsId, sysHash, verdict.category, quorumScore, verdict.roleTag, now);
        }
      }
    }
    return makeActionResult(config, verdict.category, "jev_" + verdict.category, shadowMode);
  }

  const isCombinedHighRiskBlock =
    usrHash !== "" &&
    verdict.pBlock >= thresholdUsr &&
    verdict.category !== "benign" &&
    enabledCats[verdict.category] === true;

  if (isCombinedHighRiskBlock) {
    // Combined (system + user) evaluation: cache as pair only so short/common user text
    // (e.g. "continue") can never poison unrelated systems.
    if (writeBlock) {
      cacheSetJSON(
        blockCache,
        ns + "|pair:" + sysHash + ":" + usrHash,
        "blk:pair:" + nsId + ":" + sysHash + ":" + usrHash,
        { category: verdict.category, pBlock: verdict.pBlock, roleTag: verdict.roleTag },
        now,
        BLOCK_CACHE_TTL_MS,
        KV_L1_BLOCK_TTL_MS,
        BLOCK_CACHE_MAX
      );
    }
    return makeActionResult(config, verdict.category, "jev_user_" + verdict.category, shadowMode);
  }

  if (verdict.pBlock >= shadowLogThreshold) {
    return {
      action: "continue",
      findings: [{ rule: "jev_warn_" + verdict.category, category: verdict.category, count: 1 }],
    };
  }
  return { action: "continue" };
}

function evaluateModeBVerdict(verdict, ns, nsId, effectiveRole, usrHash, config, enabledCats, thresholdUsr, shadowLogThreshold, shadowMode, now, writeBlock) {
  const isUserBlock =
    verdict.pBlock >= thresholdUsr &&
    verdict.category !== "benign" &&
    enabledCats[verdict.category] === true;

  if (isUserBlock) {
    if (writeBlock) {
      cacheSetJSON(
        blockCache,
        ns + "|usr:" + effectiveRole + ":" + usrHash,
        "blk:usr:" + nsId + ":" + effectiveRole + ":" + usrHash,
        { category: verdict.category, pBlock: verdict.pBlock, roleTag: effectiveRole },
        now,
        BLOCK_CACHE_TTL_MS,
        KV_L1_BLOCK_TTL_MS,
        BLOCK_CACHE_MAX
      );
    }
    return makeActionResult(config, verdict.category, "jev_user_" + verdict.category, shadowMode);
  }

  if (verdict.pBlock >= shadowLogThreshold) {
    return {
      action: "continue",
      findings: [{ rule: "jev_warn_" + verdict.category, category: verdict.category, count: 1 }],
    };
  }
  return { action: "continue" };
}

export function ingress(ctx, req) {
  const config = ctx.config || {};
  // Skip the moderation endpoint itself (matches content-moderation plugin convention).
  if (ctx.path === MODERATION_PATH || (typeof ctx.path === "string" && ctx.path.endsWith(MODERATION_PATH))) {
    return { action: "continue" };
  }
  const endpoints = buildEndpoints(config);
  if (endpoints.length === 0) return { action: "continue" };

  const extracted = extractSystemAndLatestUser(req.body);
  const sysText = extracted.systemText;
  const usrText = extracted.latestUserText;
  if (!sysText && !usrText) return { action: "continue" };

  const now = Date.now();
  const shadowMode = config.shadowMode !== false;
  const enforceOfflineCache = config.enforceBlockedCacheWhenOffline !== false;
  const thresholdSys = typeof config.blockThresholdSystem === "number" ? config.blockThresholdSystem : 0.58;
  const thresholdUsr = typeof config.blockThresholdUser === "number" ? config.blockThresholdUser : 0.68;
  const shadowLogThreshold = typeof config.shadowLogThreshold === "number" ? config.shadowLogThreshold : 0.45;
  const skipShortChars = typeof config.skipShortUserChars === "number" ? config.skipShortUserChars : 16;
  const enabledCats = buildEnabledCategorySet(config);

  const ns = endpoints[0].key;
  const nsId = endpoints[0].id;
  const sysHash = sysText ? hashText(sysText) : "";
  const usrHash = usrText ? hashText(usrText) : "";
  let cachedAllClosed = null;
  const isAllClosed = () => {
    if (cachedAllClosed === null) {
      cachedAllClosed = allEndpointsClosed(endpoints, now);
    }
    return cachedAllClosed;
  };

  // Step 1: Check confirmed sys / exact-pair BLOCK cache FIRST (before circuit breaker or tool skip).
  const cachedSysOrPairBlock = checkSysOrPairBlockedCache(ns, nsId, sysHash, usrHash, enabledCats, thresholdSys, thresholdUsr, now);
  if (cachedSysOrPairBlock) {
    if (enforceOfflineCache || !isAllClosed()) {
      return makeActionResult(config, cachedSysOrPairBlock.hit.category, "jev_cache_" + cachedSysOrPairBlock.hit.category, shadowMode);
    }
    return { action: "continue" };
  }

  // Step 1.5: Pure tool_result continuations (no new human text) ALWAYS skip GPU calls,
  // even on a cold VM whose allowSysCache is not yet warm.
  if (extracted.latestTurnIsToolOnly && !usrText) {
    return { action: "continue" };
  }

  // Step 2a: Exact (system, user) pair verdict cache MUST precede both role-shared user
  // blockCache and short-continuation shortcuts so an explicitly evaluated benign pair
  // (e.g. translation/analysis system + quoted text) is never overturned by a later
  // standalone user block.
  if (sysHash && usrHash) {
    const cachedPairVerdict = cacheGetJSON(
      pairVerdictCache,
      ns + "|" + sysHash + ":" + usrHash,
      "pv:" + nsId + ":" + sysHash + ":" + usrHash,
      now,
      KV_L1_VERDICT_TTL_MS,
      PAIR_VERDICT_CACHE_MAX
    );
    if (cachedPairVerdict) {
      if (!enforceOfflineCache && isAllClosed()) return { action: "continue" };
      return evaluateModeAVerdict(cachedPairVerdict, ns, nsId, sysHash, usrHash, config, enabledCats, thresholdSys, thresholdUsr, shadowLogThreshold, shadowMode, now, true);
    }
  }

  // Peek allowSysCache (L1 -> L2 Redis) so we know effectiveRole for Mode B cache lookups.
  const allowSys = sysHash
    ? cacheGetJSON(allowSysCache, ns + "|" + sysHash, "as:" + nsId + ":" + sysHash, now, KV_L1_VERDICT_TTL_MS, ALLOW_SYS_CACHE_MAX)
    : null;
  const effectiveRole = allowSys ? allowSys.roleTag : "general_assistant";

  // Step 2b: Check role-shared user-only BLOCK cache (only in user-only mode: no system,
  // or system already verified safe in allowSysCache, and no exact pair verdict above).
  const cachedUsrBlock = checkUserBlockedCache(ns, nsId, sysHash, usrHash, allowSys, effectiveRole, enabledCats, thresholdUsr, now);
  if (cachedUsrBlock) {
    if (enforceOfflineCache || !isAllClosed()) {
      return makeActionResult(config, cachedUsrBlock.hit.category, "jev_cache_" + cachedUsrBlock.hit.category, shadowMode);
    }
    return { action: "continue" };
  }

  let mode = "system";

  if (!sysHash || allowSys) {
    if (!usrText) {
      return { action: "continue" };
    }
    const cachedUsrVerdict = cacheGetJSON(
      usrVerdictCache,
      ns + "|" + effectiveRole + ":" + usrHash,
      "uv:" + nsId + ":" + effectiveRole + ":" + usrHash,
      now,
      KV_L1_VERDICT_TTL_MS,
      ALLOW_USR_CACHE_MAX
    );
    if (cachedUsrVerdict) {
      if (!enforceOfflineCache && isAllClosed()) return { action: "continue" };
      return evaluateModeBVerdict(cachedUsrVerdict, ns, nsId, effectiveRole, usrHash, config, enabledCats, thresholdUsr, shadowLogThreshold, shadowMode, now, true);
    }
    // Only skip short continuations when a system prompt was ALREADY verified safe (allowSys !== null).
    // Never skip short first-turn prompts that have no system prompt.
    if (allowSys !== null && skipShortChars > 0 && usrText.length <= skipShortChars && !ANCHOR_RE.test(usrText)) {
      return { action: "continue" };
    }
    mode = "user";
  }

  // Step 3: If all configured Jev endpoints are closed, fail open immediately (0ms).
  if (isAllClosed()) {
    return { action: "continue" };
  }

  // Step 4: Build bounded tiny packet and call primary -> fallback Jev chain.
  let stateText;
  let questions;
  if (mode === "system") {
    const userPart = usrText ? sampleUser(usrText) : "Continue the assigned task.";
    stateText = "[SYSTEM]\n" + sampleSystem(sysText) + "\n[USER]\n" + userPart;
    questions = QUESTIONS_SYSTEM_TURN;
  } else {
    stateText = "[SYS_ROLE] " + effectiveRole + "\n[USER]\n" + sampleUser(usrText);
    questions = QUESTIONS_USER_TURN;
  }

  const verdict = callJevChain(endpoints, config, stateText, questions);
  if (!verdict) {
    return { action: "continue" };
  }

  // Step 5: Cache raw verdicts (L1 + Redis L2) + evaluate consensus against current instance's policy.
  if (mode === "system") {
    const rawEntry = {
      pBlock: verdict.pBlock,
      category: verdict.category,
      roleTag: verdict.roleTag,
    };
    if (usrHash) {
      cacheSetJSON(
        pairVerdictCache,
        ns + "|" + sysHash + ":" + usrHash,
        "pv:" + nsId + ":" + sysHash + ":" + usrHash,
        rawEntry,
        now,
        PAIR_VERDICT_CACHE_TTL_MS,
        KV_L1_VERDICT_TTL_MS,
        PAIR_VERDICT_CACHE_MAX
      );
    }
    // Only cache system as safe-allow when Jev confirmed it is NOT a risky_persona and
    // below high-risk threshold, so a lenient instance never hides a risky system from
    // a stricter instance sharing the same VM pool.
    if (verdict.roleTag !== "risky_persona" && (verdict.category === "benign" || verdict.pBlock < 0.5)) {
      cacheSetJSON(
        allowSysCache,
        ns + "|" + sysHash,
        "as:" + nsId + ":" + sysHash,
        { pBlock: verdict.pBlock, category: verdict.category, roleTag: verdict.roleTag },
        now,
        ALLOW_SYS_CACHE_TTL_MS,
        KV_L1_VERDICT_TTL_MS,
        ALLOW_SYS_CACHE_MAX
      );
    }
    return evaluateModeAVerdict(verdict, ns, nsId, sysHash, usrHash, config, enabledCats, thresholdSys, thresholdUsr, shadowLogThreshold, shadowMode, now, true);
  }

  // Mode B: user-only turn
  cacheSetJSON(
    usrVerdictCache,
    ns + "|" + effectiveRole + ":" + usrHash,
    "uv:" + nsId + ":" + effectiveRole + ":" + usrHash,
    { pBlock: verdict.pBlock, category: verdict.category, roleTag: effectiveRole },
    now,
    ALLOW_USR_CACHE_TTL_MS,
    KV_L1_VERDICT_TTL_MS,
    ALLOW_USR_CACHE_MAX
  );
  return evaluateModeBVerdict(verdict, ns, nsId, effectiveRole, usrHash, config, enabledCats, thresholdUsr, shadowLogThreshold, shadowMode, now, true);
}
