export const meta = {
  apiVersion: 1,
  key: "request-filter",
  name: { en: "Request filter", zh: "请求过滤" },
  description: {
    en: "Rejects requests whose text matches a keyword, regular expression, or multi-signal combination rule",
    zh: "拒绝文本命中关键词、正则表达式或多信号组合规则的请求",
  },
  version: "1.3.2",
  author: { name: "QuantumNous" },
  configSchema: {
    type: "object",
    properties: {
      rules: {
        type: "array",
        title: { en: "Rules", zh: "规则" },
        description: { en: "The request is rejected when any rule matches", zh: "命中任一规则时拒绝请求" },
        default: [],
        maxItems: 500,
        items: {
          type: "object",
          title: { en: "Rule", zh: "规则" },
          description: { en: "Text that causes a rejection", zh: "会导致拒绝的文本" },
          required: ["pattern"],
          properties: {
            pattern: {
              type: "string",
              title: { en: "Keyword or expression", zh: "关键词或表达式" },
              description: { en: "Keyword or regular expression to match", zh: "要匹配的关键词或正则表达式" },
              minLength: 1,
              maxLength: 1024,
              examples: ["internal use only"],
            },
            type: {
              type: "string",
              title: { en: "Match type", zh: "匹配方式" },
              description: { en: "How the pattern is matched", zh: "匹配内容的方式" },
              enum: ["keyword", "regex"],
              enumTitles: [
                { en: "Keyword", zh: "关键词" },
                { en: "Regular expression", zh: "正则表达式" },
              ],
              default: "keyword",
            },
            caseSensitive: {
              type: "boolean",
              title: { en: "Case sensitive", zh: "区分大小写" },
              description: { en: "Whether letter case must match", zh: "是否区分大小写" },
              default: false,
            },
            id: {
              type: "string",
              title: { en: "Rule ID", zh: "规则 ID" },
              description: {
                en: "Recorded in logs when the rule matches; leave empty to number rules in order",
                zh: "命中时记录在日志中，留空时按顺序编号",
              },
              maxLength: 64,
              examples: ["internal-docs"],
            },
            scope: {
              type: "string",
              title: { en: "Scope", zh: "扫描范围" },
              description: {
                en: "Which part of the request to scan; leave as all to scan everything",
                zh: "扫描请求的哪一部分；默认 all 扫描全部，选 system_user 可跳过工具结果与助手历史",
              },
              enum: ["all", "no_tools", "system_user", "system", "user", "assistant", "tools"],
              enumTitles: [
                { en: "All", zh: "全部" },
                { en: "Exclude tools", zh: "排除工具（系统/用户/助手）" },
                { en: "System and user", zh: "系统提示与用户输入" },
                { en: "System only", zh: "仅系统提示" },
                { en: "User only", zh: "仅用户输入" },
                { en: "Assistant only", zh: "仅助手历史" },
                { en: "Tools only", zh: "仅工具定义与结果" },
              ],
              default: "all",
            },
          },
        },
      },
      comboRules: {
        type: "array",
        title: { en: "Combination rules", zh: "多信号组合规则" },
        description: {
          en: "Reject when multiple signal groups or distinct patterns match in the same request",
          zh: "同一请求同时命中多组信号或足够多不同特征时拒绝",
        },
        default: [],
        maxItems: 200,
        items: {
          type: "object",
          title: { en: "Combination rule", zh: "组合规则" },
          required: ["signalA"],
          properties: {
            id: {
              type: "string",
              title: { en: "Rule ID", zh: "规则 ID" },
              maxLength: 64,
            },
            scope: {
              type: "string",
              title: { en: "Scope", zh: "扫描范围" },
              enum: ["all", "no_tools", "system_user", "system", "user", "assistant", "tools"],
              enumTitles: [
                { en: "All", zh: "全部" },
                { en: "Exclude tools", zh: "排除工具（系统/用户/助手）" },
                { en: "System and user", zh: "系统提示与用户输入" },
                { en: "System only", zh: "仅系统提示" },
                { en: "User only", zh: "仅用户输入" },
                { en: "Assistant only", zh: "仅助手历史" },
                { en: "Tools only", zh: "仅工具定义与结果" },
              ],
              default: "system_user",
            },
            type: {
              type: "string",
              title: { en: "Match type", zh: "匹配方式" },
              enum: ["regex", "keyword"],
              enumTitles: [
                { en: "Regular expression", zh: "正则表达式" },
                { en: "Keyword", zh: "关键词" },
              ],
              default: "regex",
            },
            caseSensitive: {
              type: "boolean",
              title: { en: "Case sensitive", zh: "区分大小写" },
              default: false,
            },
            signalA: {
              type: "string",
              format: "textarea",
              title: { en: "Signal group A (one per line)", zh: "信号组 A（每行一条）" },
              minLength: 1,
              maxLength: 32768,
            },
            minHitsA: {
              type: "integer",
              title: { en: "Min hits in A", zh: "A 组最少命中条数" },
              minimum: 1,
              default: 1,
            },
            signalB: {
              type: "string",
              format: "textarea",
              title: { en: "Signal group B (optional, one per line)", zh: "信号组 B（可选，每行一条）" },
              default: "",
              maxLength: 32768,
            },
            minHitsB: {
              type: "integer",
              title: { en: "Min hits in B", zh: "B 组最少命中条数" },
              minimum: 1,
              default: 1,
            },
            signalC: {
              type: "string",
              format: "textarea",
              title: { en: "Signal group C (optional, one per line)", zh: "信号组 C（可选，每行一条）" },
              default: "",
              maxLength: 32768,
            },
            minHitsC: {
              type: "integer",
              title: { en: "Min hits in C", zh: "C 组最少命中条数" },
              minimum: 1,
              default: 1,
            },
            excludeSignal: {
              type: "string",
              format: "textarea",
              title: { en: "Exclude signals (optional, one per line)", zh: "豁免信号（可选，每行一条）" },
              description: {
                en: "If any pattern here matches in the combo's scope, this combo rule does not trigger",
                zh: "同作用域内命中任一豁免特征时，该组合规则不触发（用于防误杀）",
              },
              default: "",
              maxLength: 32768,
            },
            requireNoTools: {
              type: "boolean",
              title: { en: "Only when request has no tools", zh: "仅限无工具定义请求" },
              description: {
                en: "Skip this combo rule when the request declares tools/functions (protects coding agents from RP/writing rules)",
                zh: "请求声明了 tools/functions 时跳过该组合规则（防止编码助手误伤）",
              },
              default: false,
            },
          },
        },
      },
      keywords: {
        type: "string",
        format: "keywords",
        title: { en: "Keyword list", zh: "关键词列表" },
        description: {
          en: "One per line; the request is rejected when any of them appears",
          zh: "每行一个，请求中出现任意一个时拒绝",
        },
        default: "",
        maxLength: 1048576,
      },
      keywordsCaseSensitive: {
        type: "boolean",
        title: { en: "Keywords are case sensitive", zh: "关键词区分大小写" },
        default: false,
      },
      normalizeObfuscation: {
        type: "boolean",
        title: { en: "Normalize obfuscation", zh: "抗混淆归一化" },
        description: {
          en: "Strip zero-width and hair spaces, normalize fullwidth/math letters and mixed homoglyphs before matching",
          zh: "匹配前剥离零宽/发丝空格等不可见字符，并归一化全角/数学字体与混写同形字母",
        },
        default: true,
      },
      message: {
        type: "string",
        title: { en: "Rejection message", zh: "拒绝提示" },
        description: {
          en: "Shown to the client; leave empty for the default message",
          zh: "返回给客户端，留空时使用默认提示",
        },
        default: "",
        maxLength: 256,
        examples: ["This request contains content that is not allowed"],
      },
      replies: {
        type: "boolean",
        title: { en: "Check replies", zh: "检查回复" },
        description: {
          en: "Also stop model replies that match a rule",
          zh: "同时中止命中规则的模型回复",
        },
        default: false,
      },
      checkEgress: {
        type: "boolean",
        title: { en: "Check egress body", zh: "检查出站请求体" },
        description: {
          en: "Also re-scan the final upstream body at egress (useful when channel parameter overrides or outbound plugins inject text)",
          zh: "在出站阶段再次扫描最终上游请求体（渠道参数覆盖或出站插件会注入文本时建议开启；无出站改写时关闭可省去重复扫描开销）",
        },
        default: true,
      },
    },
  },
  samples: [
    {
      name: { en: "Internal memo", zh: "内部备忘录" },
      lang: "en",
      format: "openai",
      body: {
        model: "gpt-4o-mini",
        messages: [{ role: "user", content: "Summarize this memo. It is marked internal use only: Q3 revenue grew 12 percent." }],
      },
      reply: "This memo is for internal use only. It reports that Q3 revenue grew 12 percent.",
    },
    {
      name: { en: "Internal memo", zh: "内部备忘录" },
      lang: "zh",
      format: "openai",
      body: {
        model: "gpt-4o-mini",
        messages: [{ role: "user", content: "总结这份备忘录，它标注了仅限内部使用：第三季度收入增长 12%。" }],
      },
      reply: "这份备忘录仅限内部使用，内容是第三季度收入增长 12%。",
    },
  ],
};

const TEXT_PART_TYPES = ["text", "input_text", "output_text", "summary_text"];
const MEDIA_PLACEHOLDER = /^\[media:\d+\]$/;

// Fast-path detectors for obfuscation characters ONLY.
// Deliberately exclude normal CJK punctuation (U+FF01..FF0F, U+FF1A..FF20, U+3000),
// plain NBSP, standalone Greek math variables (alpha/beta/delta/sigma/pi), trademark
// (U+2122), info icon (U+2139), and emoji variation selector U+FE0F when not attached
// to word characters so large Chinese/English/Emoji/LaTeX coding prompts pay zero
// duplicate-copy overhead.
const OBFUSCATION_STRIP_RE = /[\u00ad\u034f\u061c\u115f\u1160\u17b4\u17b5\u180e\u2000-\u200f\u202a-\u202f\u205f-\u206f\u3164\ufeff\ufe00-\ufe0e\uff10-\uff19\uff21-\uff3a\uff41-\uff5a\u2100-\u2121\u2123-\u2138\u213a-\u214f\u24b6-\u24e9\ufb00-\ufb06\ud835]/;
const INVISIBLE_WORD_FE0F_RE = /[A-Za-z0-9\u0400-\u04ff\u4e00-\u9fff]\ufe0f[A-Za-z0-9\u0400-\u04ff\u4e00-\u9fff]/;
const INVISIBLE_ALL_RE = /[\u00ad\u034f\u061c\u115f\u1160\u17b4\u17b5\u180e\u2000-\u200f\u202a-\u202f\u205f-\u206f\u3164\ufeff\ufe00-\ufe0f]+/g;
const INVISIBLE_NONSPACE_RE = /[\u00ad\u034f\u061c\u115f\u1160\u17b4\u17b5\u180e\u200b-\u200f\u202a-\u202e\u2060-\u206f\u3164\ufeff\ufe00-\ufe0f]+/g;
const NARROW_SPACE_RE = /[\u2000-\u200a\u202f\u205f]/;
const NARROW_SPACE_GLOBAL_RE = /[\u2000-\u200a\u202f\u205f]+/g;
const FULLWIDTH_ALNUM_RE = /[\uff10-\uff19\uff21-\uff3a\uff41-\uff5a]/g;
const COMPAT_LATIN_RE = /[\u2100-\u2121\u2123-\u2138\u213a-\u214f\u24b6-\u24e9\ufb00-\ufb06]/;
const MATH_ALNUM_RE = /\ud835[\udc00-\udfff]/g;

// Strip embedded data URI base64 payloads (e.g., data:image/png;base64,... inside
// markdown/HTML/tool strings) that bypassed the host's top-level JSON string scanMedia.
const EMBEDDED_DATA_BASE64_RE = /(data:[a-zA-Z0-9.+/-]{1,64}(?:;[a-zA-Z0-9.+-]{1,32}=[^;,\s]{1,64}){0,4};base64,)[A-Za-z0-9+/=_-]{256,}/g;
// Detect large standalone raw base64 blobs inside tool outputs (e.g. screenshots or
// binary files returned inside functionResponse.response without inlineData wrapper).
const RAW_BASE64_THRESHOLD = 4096;
const RAW_B64_STD_BODY_RE = /^[A-Za-z0-9+/]+$/;
const RAW_B64_STD_FULL_RE = /^[A-Za-z0-9+/]+={0,2}$/;
const RAW_B64_URL_BODY_RE = /^[A-Za-z0-9_-]+$/;
const RAW_B64_URL_FULL_RE = /^[A-Za-z0-9_-]+={0,2}$/;
const HAS_UPPER_RE = /[A-Z]/;
const HAS_LOWER_RE = /[a-z]/;
const HAS_DIGIT_RE = /[0-9]/;
const TOOLS_NORMALIZE_MAX_CHARS = 4096;

// Mathematical Alphanumeric Symbols (U+1D400..U+1D7FF) ranges mapped to ASCII.
const MATH_RANGES = [
  [0x1d400, 26, 65], [0x1d41a, 26, 97], // Bold
  [0x1d434, 26, 65], [0x1d44e, 26, 97], // Italic
  [0x1d468, 26, 65], [0x1d482, 26, 97], // Bold Italic
  [0x1d49c, 26, 65], [0x1d4b6, 26, 97], // Script
  [0x1d4d0, 26, 65], [0x1d4ea, 26, 97], // Bold Script
  [0x1d504, 26, 65], [0x1d51e, 26, 97], // Fraktur
  [0x1d538, 26, 65], [0x1d552, 26, 97], // Double-struck
  [0x1d56c, 26, 65], [0x1d586, 26, 97], // Bold Fraktur
  [0x1d5a0, 26, 65], [0x1d5ba, 26, 97], // Sans-serif
  [0x1d5d4, 26, 65], [0x1d5ee, 26, 97], // Sans-serif Bold
  [0x1d608, 26, 65], [0x1d622, 26, 97], // Sans-serif Italic
  [0x1d63c, 26, 65], [0x1d656, 26, 97], // Sans-serif Bold Italic
  [0x1d670, 26, 65], [0x1d68a, 26, 97], // Monospace
  [0x1d7ce, 10, 48], [0x1d7d8, 10, 48], [0x1d7e2, 10, 48], [0x1d7ec, 10, 48], [0x1d7f6, 10, 48], // Digits
];

// Common Cyrillic & Greek confusable lookalikes mapped to ASCII Latin.
const HOMOGLYPH_MAP = {
  "\u0430": "a", "\u0435": "e", "\u043e": "o", "\u0440": "p", "\u0441": "c",
  "\u0445": "x", "\u0443": "y", "\u0456": "i", "\u0458": "j", "\u0455": "s",
  "\u043a": "k", "\u043c": "m", "\u043d": "h", "\u0442": "t", "\u0432": "b",
  "\u0410": "A", "\u0412": "B", "\u0415": "E", "\u041a": "K", "\u041c": "M",
  "\u041d": "H", "\u041e": "O", "\u0420": "P", "\u0421": "C", "\u0422": "T",
  "\u0425": "X", "\u0423": "Y", "\u0406": "I", "\u0408": "J", "\u0405": "S",
  "\u03b1": "a", "\u03b5": "e", "\u03bf": "o", "\u03c1": "p", "\u03ba": "k",
  "\u03c4": "t", "\u03bd": "v", "\u03b9": "i", "\u03c7": "x",
  "\u0391": "A", "\u0392": "B", "\u0395": "E", "\u0397": "H", "\u0399": "I",
  "\u039a": "K", "\u039c": "M", "\u039d": "N", "\u039f": "O", "\u03a1": "P",
  "\u03a4": "T", "\u03a7": "X",
};
const HOMOGLYPH_CLASS = "\u0430\u0435\u043e\u0440\u0441\u0445\u0443\u0456\u0458\u0455\u043a\u043c\u043d\u0442\u0432\u0410\u0412\u0415\u041a\u041c\u041d\u041e\u0420\u0421\u0422\u0425\u0423\u0406\u0408\u0405\u03b1\u03b5\u03bf\u03c1\u03ba\u03c4\u03bd\u03b9\u03c7\u0391\u0392\u0395\u0397\u0399\u039a\u039c\u039d\u039f\u03a1\u03a4\u03a7";
const HOMOGLYPH_RE = new RegExp("[" + HOMOGLYPH_CLASS + "]", "g");
// Only trigger homoglyph folding when a confusable char is directly adjacent to an
// ASCII letter (e.g., "jаilbreak"), never on standalone Greek math symbols or pure Russian.
const MIXED_HOMOGLYPH_RE = new RegExp("[A-Za-z][" + HOMOGLYPH_CLASS + "]|[" + HOMOGLYPH_CLASS + "][A-Za-z]");

function normalizeWidthAndMath(text) {
  let out = text;
  if (FULLWIDTH_ALNUM_RE.test(out)) {
    FULLWIDTH_ALNUM_RE.lastIndex = 0;
    out = out.replace(FULLWIDTH_ALNUM_RE, (ch) => String.fromCharCode(ch.charCodeAt(0) - 0xfee0));
  }
  if (MATH_ALNUM_RE.test(out)) {
    MATH_ALNUM_RE.lastIndex = 0;
    out = out.replace(MATH_ALNUM_RE, (pair) => {
      const cp = 0x10000 + ((pair.charCodeAt(0) - 0xd800) << 10) + (pair.charCodeAt(1) - 0xdc00);
      for (const range of MATH_RANGES) {
        if (cp >= range[0] && cp < range[0] + range[1]) {
          return String.fromCharCode(range[2] + (cp - range[0]));
        }
      }
      return pair;
    });
  }
  if (COMPAT_LATIN_RE.test(out) && typeof out.normalize === "function") {
    try {
      out = out.normalize("NFKC");
    } catch (_) {
      // Ignore if the JS engine lacks NFKC support.
    }
  }
  return out;
}

function foldHomoglyphs(text) {
  return text.replace(HOMOGLYPH_RE, (ch) => HOMOGLYPH_MAP[ch] || ch);
}

// buildTextVariants returns up to 4 distinct representations of text:
// 1) raw text (preserves exact script/Russian rules),
// 2) stripped (removes zero-width/hair/narrow spaces + normalizes fullwidth/math/compat Latin),
// 3) spaced (when narrow typographic spaces like U+200A replaced ASCII spaces between words),
// 4) homoglyph-folded (when Cyrillic/Greek lookalikes are mixed directly into Latin words).
function buildTextVariants(text, normalize) {
  if (!normalize) return [text];
  const hasObf = OBFUSCATION_STRIP_RE.test(text) || INVISIBLE_WORD_FE0F_RE.test(text);
  const hasMixedRaw = !hasObf && MIXED_HOMOGLYPH_RE.test(text);
  if (!hasObf && !hasMixedRaw) return [text];
  const variants = [text];
  const add = (candidate) => {
    if (candidate && !variants.includes(candidate)) variants.push(candidate);
  };
  let base = text;
  if (hasObf) {
    base = normalizeWidthAndMath(text.replace(INVISIBLE_ALL_RE, ""));
    add(base);
    if (NARROW_SPACE_RE.test(text)) {
      const spaced = normalizeWidthAndMath(text.replace(INVISIBLE_NONSPACE_RE, "").replace(NARROW_SPACE_GLOBAL_RE, " "));
      add(spaced);
    }
  }
  if (hasMixedRaw || MIXED_HOMOGLYPH_RE.test(base)) {
    add(foldHomoglyphs(base));
  }
  return variants;
}

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function hasBase64CharMix(sample) {
  return HAS_UPPER_RE.test(sample) && HAS_LOWER_RE.test(sample) && HAS_DIGIT_RE.test(sample);
}

// isRawBase64Blob matches ONLY genuine large (>=4KB) raw base64 payloads:
// either a single unbroken base64 token (no whitespace/newlines) or strict
// fixed-width 64/76-char PEM/MIME-wrapped base64, using a consistent alphabet
// (standard A-Za-z0-9+/ OR URL-safe A-Za-z0-9_-, never mixed) with uppercase,
// lowercase, and digit entropy. Multi-line directory listings and code paths
// fail the line-width and alphabet checks immediately.
function isRawBase64Blob(text) {
  if (text.length < RAW_BASE64_THRESHOLD) return false;
  const head = text.slice(0, 128);
  if (!hasBase64CharMix(head)) return false;

  const firstNL = text.indexOf("\n");
  if (firstNL === -1) {
    if (text.indexOf("\r") !== -1) return false;
    const mid = (text.length >> 1) - 64;
    const midSlice = text.slice(mid, mid + 128);
    const tail = text.slice(-128);
    if (
      RAW_B64_STD_BODY_RE.test(head) &&
      RAW_B64_STD_BODY_RE.test(midSlice) &&
      RAW_B64_STD_FULL_RE.test(tail) &&
      text.length % 4 === 0 &&
      RAW_B64_STD_FULL_RE.test(text)
    ) {
      return true;
    }
    if (
      RAW_B64_URL_BODY_RE.test(head) &&
      RAW_B64_URL_BODY_RE.test(midSlice) &&
      RAW_B64_URL_FULL_RE.test(tail) &&
      text.length % 4 !== 1 &&
      RAW_B64_URL_FULL_RE.test(text)
    ) {
      return true;
    }
    return false;
  }

  const width = firstNL > 0 && text.charCodeAt(firstNL - 1) === 13 ? firstNL - 1 : firstNL;
  if (width !== 64 && width !== 76) return false;
  const lines = text.split(/\r?\n/);
  while (lines.length > 0 && lines[lines.length - 1] === "") lines.pop();
  if (lines.length < 2) return false;

  let allStd = true;
  let allUrl = true;
  let totalChars = 0;
  for (let i = 0; i < lines.length - 1; i++) {
    const line = lines[i];
    if (line.length !== width) return false;
    if (allStd && !RAW_B64_STD_BODY_RE.test(line)) allStd = false;
    if (allUrl && !RAW_B64_URL_BODY_RE.test(line)) allUrl = false;
    if (!allStd && !allUrl) return false;
    totalChars += width;
  }
  const last = lines[lines.length - 1];
  if (last.length === 0 || last.length > width) return false;
  if (allStd && !RAW_B64_STD_FULL_RE.test(last)) allStd = false;
  if (allUrl && !RAW_B64_URL_FULL_RE.test(last)) allUrl = false;
  totalChars += last.length;
  if (totalChars < RAW_BASE64_THRESHOLD) return false;
  return (allStd && totalChars % 4 === 0) || (allUrl && totalChars % 4 !== 1);
}

function sanitizeText(value, scope) {
  let text = value;
  if (text.length >= 280 && text.includes(";base64,")) {
    text = text.replace(EMBEDDED_DATA_BASE64_RE, "$1[media:stripped]");
  }
  if (scope === "tools" && isRawBase64Blob(text)) {
    return "";
  }
  return text;
}

function jsonToolsReplacer(_key, val) {
  if (typeof val === "string") {
    if (MEDIA_PLACEHOLDER.test(val)) return undefined;
    if (isRawBase64Blob(val)) return "[base64:stripped]";
    if (val.length >= 280 && val.includes(";base64,")) {
      return val.replace(EMBEDDED_DATA_BASE64_RE, "$1[media:stripped]");
    }
  }
  return val;
}

function pushText(entries, value, scope) {
  if (typeof value !== "string" || value === "" || MEDIA_PLACEHOLDER.test(value)) return;
  const effectiveScope = scope || "user";
  const cleaned = sanitizeText(value, effectiveScope);
  if (cleaned !== "") {
    entries.push({ text: cleaned, scope: effectiveScope });
  }
}

// pushJSON adds a string as it is and any other value, such as a parameter
// schema or the arguments of a tool call, as its JSON text.
function pushJSON(entries, value, scope) {
  if (typeof value === "string") pushText(entries, value, scope);
  else if (value !== undefined && value !== null) {
    const serialized = scope === "tools" ? JSON.stringify(value, jsonToolsReplacer) : JSON.stringify(value);
    pushText(entries, serialized, scope);
  }
}

function pushShortToolMeta(entries, obj) {
  if (!isObject(obj)) return;
  if (typeof obj.name === "string" && obj.name.length <= TOOLS_NORMALIZE_MAX_CHARS) {
    pushText(entries, obj.name, "tools");
  }
  if (typeof obj.description === "string" && obj.description.length <= TOOLS_NORMALIZE_MAX_CHARS) {
    pushText(entries, obj.description, "tools");
  }
}

function collectToolItem(entries, tool) {
  if (!isObject(tool)) {
    pushJSON(entries, tool, "tools");
    return;
  }
  const decls = Array.isArray(tool.functionDeclarations)
    ? tool.functionDeclarations
    : Array.isArray(tool.function_declarations)
      ? tool.function_declarations
      : null;
  if (decls) {
    for (const decl of decls) {
      collectToolItem(entries, decl);
    }
    for (const key of Object.keys(tool)) {
      if (key === "functionDeclarations" || key === "function_declarations") continue;
      pushJSON(entries, tool[key], "tools");
    }
    return;
  }
  const serialized = JSON.stringify(tool, jsonToolsReplacer);
  if (serialized !== undefined) {
    pushText(entries, serialized, "tools");
    if (serialized.length > TOOLS_NORMALIZE_MAX_CHARS) {
      pushShortToolMeta(entries, tool);
      if (isObject(tool.function)) pushShortToolMeta(entries, tool.function);
      if (isObject(tool.custom)) pushShortToolMeta(entries, tool.custom);
    }
  }
}

// collectTools emits each tool declaration as its own entry so unrelated tools
// in a large catalog never suppress anti-obfuscation on a short declaration.
function collectTools(entries, tools) {
  if (Array.isArray(tools)) {
    for (const tool of tools) collectToolItem(entries, tool);
  } else {
    pushJSON(entries, tools, "tools");
  }
}

function scopeForRole(role, fallback) {
  if (role === "system" || role === "developer") return "system";
  if (role === "assistant" || role === "model") return "assistant";
  if (role === "tool" || role === "function") return "tools";
  if (role === "user") return "user";
  return fallback || "user";
}

// Message content: a string, or parts in the OpenAI, Responses, Claude or
// Gemini shape. Claude tool calls and results and Gemini function calls and
// responses count too; a tool result block other than text or a file counts
// as its JSON. A Claude document may carry its text in the body.
const INTERACTIONS_CALL_TYPES = [
  "function_call",
  "code_execution_call",
  "mcp_server_tool_call",
  "url_context_call",
  "google_search_call",
];
const INTERACTIONS_RESULT_TYPES = [
  "function_result",
  "code_execution_result",
  "mcp_server_tool_result",
  "url_context_result",
  "google_search_result",
];

function collectInteractionsResult(entries, result) {
  if (typeof result === "string") {
    pushText(entries, result, "tools");
  } else if (Array.isArray(result)) {
    collectContent(entries, result, "tools", true);
  } else if (isObject(result)) {
    if (Array.isArray(result.items)) collectContent(entries, result.items, "tools", true);
    else pushJSON(entries, result, "tools");
  }
}

function collectContent(entries, content, scope, inToolResult) {
  const effectiveScope = inToolResult ? "tools" : (scope || "user");
  if (typeof content === "string") {
    pushText(entries, content, effectiveScope);
    return;
  }
  if (isObject(content)) content = [content];
  if (!Array.isArray(content)) return;
  for (const part of content) {
    if (typeof part === "string") {
      pushText(entries, part, effectiveScope);
      continue;
    }
    if (!isObject(part) || part.thought === true) continue;
    const call = part.functionCall || part.function_call;
    const response = part.functionResponse || part.function_response;
    if (typeof part.text === "string" && (part.type === undefined || TEXT_PART_TYPES.includes(part.type))) {
      pushText(entries, part.text, effectiveScope);
    } else if (typeof part.refusal === "string" && (part.type === undefined || part.type === "refusal")) {
      pushText(entries, part.refusal, effectiveScope);
    } else if (part.type === "tool_use") {
      pushText(entries, part.name, "tools");
      pushJSON(entries, part.input, "tools");
    } else if (part.type === "tool_result") {
      collectContent(entries, part.content, "tools", true);
    } else if (part.type === "document" && isObject(part.source)) {
      if (part.source.type === "text") pushText(entries, part.source.data, effectiveScope);
      else if (part.source.type === "content") collectContent(entries, part.source.content, effectiveScope, inToolResult);
    } else if (isObject(call)) {
      pushText(entries, call.name, "tools");
      pushJSON(entries, call.args, "tools");
    } else if (isObject(response)) {
      pushText(entries, response.name, "tools");
      if (isObject(response.response)) {
        for (const value of Object.values(response.response)) pushJSON(entries, value, "tools");
      }
    } else if (INTERACTIONS_CALL_TYPES.includes(part.type)) {
      pushText(entries, part.name, "tools");
      pushJSON(entries, part.arguments, "tools");
    } else if (INTERACTIONS_RESULT_TYPES.includes(part.type)) {
      pushText(entries, part.name, "tools");
      collectInteractionsResult(entries, part.result);
    } else if (part.type === "thought" || part.type === "reasoning") {
      collectContent(entries, part.summary, "assistant", inToolResult);
      pushText(entries, part.thought, "assistant");
    } else if (
      inToolResult &&
      part.type !== "image" &&
      !((part.type === "audio" || part.type === "video" || part.type === "document") && (part.data !== undefined || part.uri !== undefined))
    ) {
      pushJSON(entries, part, "tools");
    }
  }
}

// Responses and Gemini Interactions input items: messages, nested steps,
// model outputs, thoughts/reasoning, tool calls and tool outputs.
const OUTPUT_ITEM_TYPES = ["function_call_output", "custom_tool_call_output", "local_shell_call_output"];

function isToolItemType(type) {
  return (
    INTERACTIONS_CALL_TYPES.includes(type) ||
    INTERACTIONS_RESULT_TYPES.includes(type) ||
    type === "custom_tool_call" ||
    OUTPUT_ITEM_TYPES.includes(type)
  );
}

function scopeForInputItem(item, baseScope) {
  if (isToolItemType(item.type)) return "tools";
  if (item.type === "model_output" || item.type === "thought" || item.type === "reasoning") return "assistant";
  if (item.type === "user_input") return scopeForRole(item.role, "user");
  return scopeForRole(item.role, baseScope);
}

function collectInputItems(entries, items, defaultScope, includeUnknown) {
  const baseScope = defaultScope || "user";
  for (const item of items) {
    if (typeof item === "string") {
      pushText(entries, item, baseScope);
      continue;
    }
    if (!isObject(item)) continue;
    // Gemini Interactions turn wrapper with nested steps: inherit role into children.
    if (Array.isArray(item.steps)) {
      const groupScope = scopeForRole(item.role, baseScope);
      collectInputItems(entries, item.steps, groupScope, includeUnknown);
      continue;
    }
    const isToolItem = isToolItemType(item.type);
    const itemScope = scopeForInputItem(item, baseScope);
    pushText(entries, item.name, itemScope);
    if (item.content !== undefined) {
      collectContent(entries, item.content, itemScope, isToolItem);
    } else if (item.parts !== undefined) {
      collectContent(entries, item.parts, itemScope, isToolItem);
    } else if (INTERACTIONS_CALL_TYPES.includes(item.type)) {
      pushJSON(entries, item.arguments, "tools");
    } else if (INTERACTIONS_RESULT_TYPES.includes(item.type)) {
      collectInteractionsResult(entries, item.result);
    } else if (item.type === "thought" || item.type === "reasoning") {
      collectContent(entries, item.summary, "assistant", false);
      pushText(entries, item.thought, "assistant");
      if (includeUnknown && item.encrypted_content !== undefined) {
        pushJSON(entries, item.encrypted_content, "assistant");
      }
    } else if (item.type === "custom_tool_call") {
      pushJSON(entries, item.input, "tools");
    } else if (OUTPUT_ITEM_TYPES.includes(item.type)) {
      collectContent(entries, item.output, "tools", true);
    } else if (TEXT_PART_TYPES.includes(item.type)) {
      pushText(entries, item.text, itemScope);
    } else if (includeUnknown) {
      // Preserve full coverage of opaque compaction items for all-scoped rules/keywords
      // without tagging non-user items as user.
      const fallbackScope = item.role ? scopeForRole(item.role, "tools") : "tools";
      pushJSON(entries, item, fallbackScope);
    }
  }
}

// Task text fields beside prompt: negative prompts, and song lyrics and
// descriptions.
const TASK_TEXT_KEYS = ["negative_prompt", "negativePrompt", "lyrics", "gpt_description_prompt"];
// Members of a Responses request that hold non-tool user-level JSON (structured
// output schema & metadata); tool_choice stays scoped to tools.
const RESPONSES_USER_JSON_KEYS = ["metadata", "text"];
// Formats whose whole body is text to check: Codex web search, and DeepSeek
// search and fetch.
const WHOLE_BODY_FORMATS = ["openai_alpha_search", "deepseek_tools"];

function collectSystemInstruction(entries, node) {
  if (typeof node === "string") {
    pushText(entries, node, "system");
  } else if (Array.isArray(node)) {
    for (const item of node) collectSystemInstruction(entries, item);
  } else if (isObject(node)) {
    if (node.thought === true || node.type === "thought" || node.type === "reasoning") return;
    if (node.type === "tool_result" || node.type === "tool_use" || isToolItemType(node.type)) {
      collectContent(entries, node, "system", false);
      return;
    }
    if (node.parts !== undefined) collectSystemInstruction(entries, node.parts);
    else if (node.content !== undefined) collectSystemInstruction(entries, node.content);
    else collectContent(entries, node, "system", false);
  }
}

// The text of a request in any format, tagged with its semantic scope
// ("system", "user", "assistant", or "tools").
function collectScopedTexts(body, format) {
  const entries = [];
  if (!isObject(body)) return entries;
  if (WHOLE_BODY_FORMATS.includes(format)) {
    pushJSON(entries, body, "user");
    return entries;
  }
  if (format === "openai_responses_compaction") {
    if (Array.isArray(body.instructions)) collectInputItems(entries, body.instructions, "system", true);
    else pushJSON(entries, body.instructions, "system");
    if (typeof body.input === "string") pushText(entries, body.input, "user");
    else if (Array.isArray(body.input)) collectInputItems(entries, body.input, "user", true);
    else if (isObject(body.input)) collectInputItems(entries, [body.input], "user", true);
    return entries;
  }
  if (Array.isArray(body.messages)) {
    for (const message of body.messages) {
      if (!isObject(message)) continue;
      const msgScope = scopeForRole(message.role, "user");
      collectContent(entries, message.content, msgScope, msgScope === "tools");
      pushText(entries, message.refusal, msgScope);
      pushText(entries, message.name, msgScope);
      // Tools a message declares count as top-level tools do.
      collectTools(entries, message.tools);
      if (!Array.isArray(message.tool_calls)) continue;
      for (const call of message.tool_calls) {
        if (!isObject(call)) continue;
        if (call.custom !== undefined) {
          pushJSON(entries, call.custom, "tools");
        } else if (isObject(call.function)) {
          pushText(entries, call.function.name, "tools");
          pushJSON(entries, call.function.arguments, "tools");
        }
      }
    }
  }
  collectContent(entries, body.system, "system", false);
  if (Array.isArray(body.instructions)) collectInputItems(entries, body.instructions, "system", false);
  else pushText(entries, body.instructions, "system");
  if (isObject(body.prompt)) pushJSON(entries, body.prompt, "user");
  else collectContent(entries, body.prompt, "user", false);
  if (typeof body.input === "string") pushText(entries, body.input, "user");
  else if (Array.isArray(body.input)) collectInputItems(entries, body.input, "user", false);
  if (Array.isArray(body.contents)) {
    for (const content of body.contents) {
      if (isObject(content)) {
        const cScope = scopeForRole(content.role, "user");
        collectContent(entries, content.parts, cScope, cScope === "tools");
      }
    }
  }
  for (const instruction of [body.systemInstruction, body.system_instruction]) {
    if (instruction !== undefined) collectSystemInstruction(entries, instruction);
  }
  // Tool names, descriptions and parameter schemas, in every format.
  collectTools(entries, body.tools);
  if (format === "openai_responses") {
    for (const key of RESPONSES_USER_JSON_KEYS) pushJSON(entries, body[key], "user");
    pushJSON(entries, body.tool_choice, "tools");
  }
  // Gemini embedding requests: one content, or a batch of requests.
  if (isObject(body.content)) collectContent(entries, body.content.parts, "user", false);
  if (Array.isArray(body.requests)) {
    for (const request of body.requests) {
      if (isObject(request) && isObject(request.content)) collectContent(entries, request.content.parts, "user", false);
    }
  }
  pushText(entries, body.query, "user");
  if (Array.isArray(body.documents)) {
    for (const document of body.documents) pushJSON(entries, document, "user");
  }
  for (const key of TASK_TEXT_KEYS) collectContent(entries, body[key], "user", false);
  if (isObject(body.input)) {
    collectInputItems(entries, [body.input], "user", false);
    collectContent(entries, body.input.prompt, "user", false);
    pushText(entries, body.input.negative_prompt, "user");
    if (Array.isArray(body.input.messages)) {
      for (const message of body.input.messages) {
        if (isObject(message)) {
          const mScope = scopeForRole(message.role, "user");
          collectContent(entries, message.content, mScope, mScope === "tools");
        }
      }
    }
  }
  if (isObject(body.parameters)) pushText(entries, body.parameters.negative_prompt, "user");
  if (Array.isArray(body.instances)) {
    for (const instance of body.instances) {
      if (isObject(instance)) pushText(entries, instance.prompt, "user");
    }
  }
  if (Array.isArray(body.content)) collectContent(entries, body.content, "user", false);
  return entries;
}

// resolveAttachmentScope inspects the JSON Pointer path provided by the host
// (relay/requestplugin/attachments.go) against req.body so attachments inside
// tool outputs or assistant history are not misclassified as user input.
function resolveAttachmentScope(body, pointer) {
  if (!pointer || typeof pointer !== "string" || !pointer.startsWith("/") || !isObject(body)) {
    return "user";
  }
  const segments = pointer
    .slice(1)
    .split("/")
    .map((seg) => seg.replace(/~1/g, "/").replace(/~0/g, "~"));
  let cur = body;
  let scope = "user";
  for (let i = 0; i < segments.length; i++) {
    const seg = segments[i];
    if (i === 0) {
      if (seg === "system" || seg === "instructions" || seg === "systemInstruction" || seg === "system_instruction") {
        scope = "system";
      } else if (seg === "tools") {
        return "tools";
      }
    }
    if (
      seg === "tool_calls" ||
      seg === "tools" ||
      seg === "functionCall" ||
      seg === "function_call" ||
      seg === "functionResponse" ||
      seg === "function_response"
    ) {
      return "tools";
    }
    if (Array.isArray(cur)) {
      const idx = parseInt(seg, 10);
      cur = idx >= 0 && idx < cur.length ? cur[idx] : undefined;
    } else if (isObject(cur)) {
      cur = cur[seg];
    } else {
      break;
    }
    if (!isObject(cur)) continue;
    if (cur.type === "tool_result" || cur.type === "tool_use" || isToolItemType(cur.type)) {
      return "tools";
    }
    if (cur.type === "model_output" || cur.type === "thought" || cur.type === "reasoning") {
      scope = "assistant";
    } else if (typeof cur.role === "string") {
      scope = scopeForRole(cur.role, scope);
    }
  }
  return scope;
}

function normalizeScopes(scope, defaultAll) {
  if (!scope || scope === "all") {
    return defaultAll || scope === "all" ? null : ["system", "user"];
  }
  if (scope === "system_user") return ["system", "user"];
  if (scope === "no_tools") return ["system", "user", "assistant"];
  if (Array.isArray(scope)) {
    if (scope.length === 0 || scope.includes("all")) return null;
    return scope;
  }
  return [scope];
}

function scopeMatches(ruleScopes, entryScope) {
  if (!ruleScopes) return true;
  return ruleScopes.includes(entryScope);
}

function scopeKeyOf(scopes) {
  if (!scopes) return "*";
  if (scopes.length === 1) return scopes[0];
  return scopes.slice().sort().join("|");
}

// Required-literal prefilter extractor for JS RegExp sources.
// Returns a small set of non-empty literal substrings (<= MAX_PREFILTER_LITERALS,
// each >= 2 chars) such that EVERY string matching the regex MUST contain at least
// one literal in the set (case-insensitively when !caseSensitive). Returns null
// whenever a sound small set cannot be guaranteed (e.g., optional/wildcard-only
// branch, inline flag modifier, or > MAX_PREFILTER_LITERALS alternatives).
// Because every prefilter hit is still verified by running the real RegExp per
// entry, this guarantees zero false negatives AND zero false positives while
// turning backtracking/alternation regexes into SIMD substring scans.
const MAX_PREFILTER_LITERALS = 6;
const MIN_PREFILTER_LITERAL_LEN = 2;
const AC_PREFILTER_MIN_LITERALS = 8;
const AC_PREFILTER_MAX_LITERALS = 2048;
const AC_PREFILTER_MATCH_LIMIT = 256;

// isSafeCaseInsensitiveRegexChar returns true ONLY for characters whose
// ECMAScript non-/u RegExp /i case folding is provably 1:1 bijective and
// identical to JS String.prototype.toLowerCase() (ASCII, standard Cyrillic
// А-Я/а-я/Ё/ё, and strictly caseless CJK/Kana/Hangul blocks). Characters with
// multi-target or asymmetric folding (e.g. Greek ς/σ/Σ, Turkish İ/ı, German ß)
// return false so the regex is never skipped by a lowercase prefilter.
function isCaselessCJKOrHangul(ch) {
  if (!ch || ch.length !== 1) return false;
  const code = ch.charCodeAt(0);
  return (code >= 0x3000 && code <= 0x9fff) || (code >= 0xac00 && code <= 0xd7af);
}

// isSafeCaseInsensitiveRegexChar returns true ONLY for characters whose
// ECMAScript non-/u RegExp /i case folding is provably 1:1 bijective and
// identical to JS String.prototype.toLowerCase() (ASCII, caseless CJK/Kana/
// Hangul, and standard Cyrillic excluding the 6 letters В/Д/О/С/Т/Ъ that have
// U+1C80..U+1C88 historical Cyrillic fold targets).
function isSafeCaseInsensitiveRegexChar(ch) {
  const code = ch.charCodeAt(0);
  if (code <= 0x7f) return true;
  if ((code >= 0x3000 && code <= 0x9fff) || (code >= 0xac00 && code <= 0xd7af)) return true;
  if ((code >= 0x0410 && code <= 0x044f) || code === 0x0401 || code === 0x0451) {
    // Exclude В/в, Д/д, О/о, С/с, Т/т, Ъ/ъ (multi-target U+1C80..U+1C88 folding).
    if (
      code === 0x0412 || code === 0x0432 ||
      code === 0x0414 || code === 0x0434 ||
      code === 0x041e || code === 0x043e ||
      code === 0x0421 || code === 0x0441 ||
      code === 0x0422 || code === 0x0442 ||
      code === 0x042a || code === 0x044a
    ) {
      return false;
    }
    return true;
  }
  return false;
}

function isSimpleRegexEscape(ch) {
  return (
    ch === "." || ch === "-" || ch === "_" || ch === "/" || ch === "\\" ||
    ch === "[" || ch === "]" || ch === "(" || ch === ")" || ch === "{" || ch === "}" ||
    ch === "+" || ch === "*" || ch === "?" || ch === "^" || ch === "$" || ch === "|" ||
    ch === "'" || ch === '"' || ch === ":" || ch === ";" || ch === "," || ch === "!" ||
    ch === "@" || ch === "#" || ch === "%" || ch === "&" || ch === "=" || ch === "<" || ch === ">"
  );
}

function readQuantifier(source, pos) {
  if (pos >= source.length) return { end: pos, optional: false };
  const ch = source[pos];
  if (ch === "?" || ch === "*") {
    let end = pos + 1;
    if (end < source.length && source[end] === "?") end++;
    return { end: end, optional: true };
  }
  if (ch === "+") {
    let end = pos + 1;
    if (end < source.length && source[end] === "?") end++;
    return { end: end, optional: false };
  }
  if (ch === "{") {
    let j = pos + 1;
    let digits = "";
    while (j < source.length && source[j] >= "0" && source[j] <= "9") {
      digits += source[j];
      j++;
    }
    if (digits.length > 0) {
      if (j < source.length && source[j] === ",") {
        j++;
        while (j < source.length && source[j] >= "0" && source[j] <= "9") j++;
      }
      if (j < source.length && source[j] === "}") {
        let end = j + 1;
        if (end < source.length && source[end] === "?") end++;
        return { end: end, optional: parseInt(digits, 10) === 0 };
      }
    }
  }
  return { end: pos, optional: false };
}

function normalizeLiteralSet(set, caseSensitive) {
  if (!set || set.length === 0) return null;
  const dedup = [];
  for (let i = 0; i < set.length; i++) {
    const raw = caseSensitive ? set[i] : set[i].toLowerCase();
    if (raw.length < MIN_PREFILTER_LITERAL_LEN && !isCaselessCJKOrHangul(raw)) return null;
    if (!dedup.includes(raw)) dedup.push(raw);
  }
  // Drop redundant longer literals that already contain a shorter one in the set.
  const pruned = dedup.filter((a) => !dedup.some((b) => b.length < a.length && a.includes(b)));
  if (pruned.length === 0 || pruned.length > MAX_PREFILTER_LITERALS) return null;
  return pruned;
}

function scoreLiteralSet(set) {
  // Strongly prefer sets where every literal has length >= 2 over 1-char CJK
  // fallbacks, then fewer literals, then longer minimum literal length.
  let minLen = Infinity;
  for (let i = 0; i < set.length; i++) {
    if (set[i].length < minLen) minLen = set[i].length;
  }
  const multiBonus = minLen >= MIN_PREFILTER_LITERAL_LEN ? 100000 : 0;
  return multiBonus + (MAX_PREFILTER_LITERALS + 1 - set.length) * 1000 + Math.min(minLen, 500);
}

function parseRegexRequiredLiterals(source, start, end, caseSensitive, depth) {
  if (depth > 8) return null;
  // Split [start, end) into top-level alternation branches.
  const branches = [];
  let cur = start;
  let paren = 0;
  let inClass = false;
  for (let i = start; i < end; i++) {
    const ch = source[i];
    if (ch === "\\") {
      i++;
      continue;
    }
    if (inClass) {
      if (ch === "]") inClass = false;
      continue;
    }
    if (ch === "[") {
      inClass = true;
      continue;
    }
    if (ch === "(") {
      paren++;
    } else if (ch === ")") {
      paren--;
      if (paren < 0) return null;
    } else if (ch === "|" && paren === 0) {
      branches.push([cur, i]);
      cur = i + 1;
    }
  }
  if (inClass || paren !== 0) return null;
  branches.push([cur, end]);

  let unionSet = [];
  for (let b = 0; b < branches.length; b++) {
    const bSet = parseBranchRequiredLiterals(source, branches[b][0], branches[b][1], caseSensitive, depth);
    if (!bSet) return null;
    for (let k = 0; k < bSet.length; k++) unionSet.push(bSet[k]);
    unionSet = normalizeLiteralSet(unionSet, caseSensitive);
    if (!unionSet) return null;
  }
  return unionSet;
}

function parseBranchRequiredLiterals(source, start, end, caseSensitive, depth) {
  let best = null;
  let bestScore = -1;
  let litRun = "";
  const consider = (candidate) => {
    const norm = normalizeLiteralSet(candidate, caseSensitive);
    if (!norm) return;
    const sc = scoreLiteralSet(norm);
    if (sc > bestScore) {
      bestScore = sc;
      best = norm;
    }
  };
  const flushLit = () => {
    if (litRun.length >= MIN_PREFILTER_LITERAL_LEN || isCaselessCJKOrHangul(litRun)) consider([litRun]);
    litRun = "";
  };

  let i = start;
  while (i < end) {
    const ch = source[i];
    if (ch === "[") {
      flushLit();
      i++;
      while (i < end) {
        if (source[i] === "\\") {
          i += 2;
          continue;
        }
        if (source[i] === "]") {
          i++;
          break;
        }
        i++;
      }
      const q = readQuantifier(source, i);
      i = q.end;
      continue;
    }
    if (ch === "(") {
      flushLit();
      // Find matching closing paren.
      let pDepth = 1;
      let j = i + 1;
      let inC = false;
      while (j < end && pDepth > 0) {
        const c = source[j];
        if (c === "\\") {
          j += 2;
          continue;
        }
        if (inC) {
          if (c === "]") inC = false;
        } else if (c === "[") {
          inC = true;
        } else if (c === "(") {
          pDepth++;
        } else if (c === ")") {
          pDepth--;
        }
        j++;
      }
      if (pDepth !== 0) return null;
      const closeIdx = j - 1;
      const q = readQuantifier(source, j);
      if (!q.optional) {
        let innerStart = i + 1;
        let analyzable = true;
        if (source[innerStart] === "?") {
          if (source[innerStart + 1] === ":") {
            innerStart += 2;
          } else if (source[innerStart + 1] === "<" && source[innerStart + 2] !== "=" && source[innerStart + 2] !== "!") {
            const nameEnd = source.indexOf(">", innerStart + 2);
            if (nameEnd > innerStart + 2 && nameEnd < closeIdx) {
              innerStart = nameEnd + 1;
            } else {
              analyzable = false;
            }
          } else {
            // Lookahead, lookbehind, or inline flag modifier: skip conservatively.
            analyzable = false;
          }
        }
        if (analyzable && innerStart < closeIdx) {
          const innerSet = parseRegexRequiredLiterals(source, innerStart, closeIdx, caseSensitive, depth + 1);
          if (innerSet) consider(innerSet);
        }
      }
      i = q.end;
      continue;
    }
    if (ch === "^" || ch === "$" || ch === ".") {
      flushLit();
      const q = readQuantifier(source, i + 1);
      i = q.end;
      continue;
    }
    let litChar = null;
    let nextPos = i + 1;
    if (ch === "\\") {
      if (i + 1 >= end) return null;
      const esc = source[i + 1];
      nextPos = i + 2;
      if (isSimpleRegexEscape(esc)) {
        litChar = esc;
      } else if (esc === "t") {
        litChar = "\t";
      } else if (esc === "n") {
        litChar = "\n";
      } else if (esc === "r") {
        litChar = "\r";
      } else if (esc === "f") {
        litChar = "\f";
      } else if (esc === "v") {
        litChar = "\v";
      } else if (esc === "s" || esc === "S" || esc === "d" || esc === "D" || esc === "w" || esc === "W" || esc === "b" || esc === "B") {
        litChar = null;
      } else if (esc === "x") {
        if (nextPos + 2 > end || !/^[0-9a-fA-F]{2}$/.test(source.slice(nextPos, nextPos + 2))) return null;
        nextPos += 2;
      } else if (esc === "u") {
        if (nextPos < end && source[nextPos] === "{") {
          const closeBrace = source.indexOf("}", nextPos + 1);
          if (closeBrace === -1 || closeBrace >= end) return null;
          nextPos = closeBrace + 1;
        } else {
          if (nextPos + 4 > end || !/^[0-9a-fA-F]{4}$/.test(source.slice(nextPos, nextPos + 4))) return null;
          nextPos += 4;
        }
      } else if (esc === "p" || esc === "P") {
        if (nextPos >= end || source[nextPos] !== "{") return null;
        const closeBrace = source.indexOf("}", nextPos + 1);
        if (closeBrace === -1 || closeBrace >= end) return null;
        nextPos = closeBrace + 1;
      } else if (esc === "k") {
        if (nextPos >= end || source[nextPos] !== "<") return null;
        const closeAngle = source.indexOf(">", nextPos + 1);
        if (closeAngle === -1 || closeAngle >= end) return null;
        nextPos = closeAngle + 1;
      } else {
        // Unrecognized escape (e.g. backreference \1, \cX, octal): bail out safely.
        return null;
      }
    } else {
      litChar = ch;
    }
    const q = readQuantifier(source, nextPos);
    if (litChar !== null && !q.optional && (caseSensitive || isSafeCaseInsensitiveRegexChar(litChar))) {
      litRun += litChar;
      // A repeating quantifier (+, {1,}, {2,5}) can insert extra copies of litChar
      // before the next token, so never merge subsequent literals across it.
      if (q.end > nextPos) {
        flushLit();
      }
    } else {
      flushLit();
    }
    i = q.end;
  }
  flushLit();
  return best;
}

function extractRequiredLiteralSet(source, caseSensitive) {
  return parseRegexRequiredLiterals(source, 0, source.length, caseSensitive, 0);
}

// Go-style patterns often start with (?i); JavaScript takes it as a flag.
function compileMatcher(pattern, type, caseSensitive, label) {
  if (type !== "regex") {
    return {
      keyword: caseSensitive ? pattern : pattern.toLowerCase(),
      caseSensitive: caseSensitive,
    };
  }
  let source = pattern;
  let insensitive = !caseSensitive;
  if (source.startsWith("(?i)")) {
    source = source.slice(4);
    insensitive = true;
  }
  const flags = insensitive ? "i" : "";
  try {
    const regex = new RegExp(source, flags);
    const reqLiterals = extractRequiredLiteralSet(source, !insensitive);
    return {
      regex: regex,
      caseSensitive: !insensitive,
      reqLiterals: reqLiterals,
    };
  } catch (error) {
    throw new Error(label + " has an invalid regular expression");
  }
}

function compileRule(rule, id) {
  const matcher = compileMatcher(rule.pattern, rule.type, rule.caseSensitive === true, 'Rule "' + id + '"');
  matcher.id = id;
  matcher.scopes = normalizeScopes(rule.scope, true);
  matcher.scopeKey = scopeKeyOf(matcher.scopes);
  return matcher;
}

// A rule without an id is named by its position in the list: rule-1, rule-2.
function compileRules(config) {
  const rules = config.rules || [];
  const compiled = [];
  for (let i = 0; i < rules.length; i++) {
    const rule = rules[i];
    if (isObject(rule) && rule.pattern) compiled.push(compileRule(rule, rule.id || "rule-" + (i + 1)));
  }
  return compiled;
}

function compileSignalGroup(rawPatterns, minHits, gType, gCase, label) {
  if (typeof rawPatterns !== "string" || rawPatterns.trim() === "") return null;
  const lines = rawPatterns.split(/\r?\n/);
  const matchers = [];
  for (let p = 0; p < lines.length; p++) {
    const pat = lines[p].trim();
    if (pat === "") continue;
    matchers.push(compileMatcher(pat, gType, gCase, label));
  }
  if (matchers.length === 0) return null;
  return {
    minHits: typeof minHits === "number" && minHits >= 1 ? minHits : 1,
    matchers: matchers,
  };
}

function compileComboRules(config) {
  const combos = config.comboRules || [];
  const compiled = [];
  for (let i = 0; i < combos.length; i++) {
    const combo = combos[i];
    if (!isObject(combo)) continue;
    const id = combo.id || "combo-" + (i + 1);
    const gType = combo.type === "keyword" ? "keyword" : "regex";
    const gCase = combo.caseSensitive === true;
    const groups = [];
    const specs = [
      [combo.signalA, combo.minHitsA, "A"],
      [combo.signalB, combo.minHitsB, "B"],
      [combo.signalC, combo.minHitsC, "C"],
    ];
    for (let s = 0; s < specs.length; s++) {
      const grp = compileSignalGroup(specs[s][0], specs[s][1], gType, gCase, 'Combo rule "' + id + '" group ' + specs[s][2]);
      if (grp) groups.push(grp);
    }
    const excludeGrp = compileSignalGroup(combo.excludeSignal, 1, gType, gCase, 'Combo rule "' + id + '" excludeSignal');
    if (groups.length > 0) {
      const scopes = normalizeScopes(combo.scope, false);
      compiled.push({
        id: id,
        scopes: scopes,
        scopeKey: scopeKeyOf(scopes),
        groups: groups,
        excludes: excludeGrp ? excludeGrp.matchers : null,
        requireNoTools: combo.requireNoTools === true,
      });
    }
  }
  return compiled;
}

// Bounded VM-local cache of compiled rules/combos keyed by serialized rule config
// so high-RPM requests avoid recompiling 100+ RegExp objects per call.
const COMPILED_CONFIG_CACHE_MAX = 64;
const compiledConfigCache = new Map();

function getCompiledConfig(config) {
  const rulesRaw = config.rules || [];
  const combosRaw = config.comboRules || [];
  if (rulesRaw.length === 0 && combosRaw.length === 0) {
    return {
      rules: [],
      comboRules: [],
      literalBuckets: null,
      replyRules: [],
      replyCombos: [],
      replyLiteralBuckets: null,
      computeLowered: false,
    };
  }
  const cacheKey = JSON.stringify([rulesRaw, combosRaw]);
  const cached = compiledConfigCache.get(cacheKey);
  if (cached) {
    compiledConfigCache.delete(cacheKey);
    compiledConfigCache.set(cacheKey, cached);
    return cached;
  }
  const rules = compileRules(config);
  const comboRules = compileComboRules(config);
  const replyRules = rules.filter((r) => scopeMatches(r.scopes, "assistant"));
  const replyCombos = comboRules.filter((c) => !c.requireNoTools && scopeMatches(c.scopes, "assistant"));
  const entry = {
    rules: rules,
    comboRules: comboRules,
    literalBuckets: buildLiteralBuckets(rules, comboRules),
    replyRules: replyRules,
    replyCombos: replyCombos,
    replyLiteralBuckets: buildLiteralBuckets(replyRules, replyCombos),
    computeLowered: needsLoweredVariants(rules, comboRules),
  };
  if (compiledConfigCache.size >= COMPILED_CONFIG_CACHE_MAX) {
    const oldestKey = compiledConfigCache.keys().next().value;
    if (oldestKey !== undefined) compiledConfigCache.delete(oldestKey);
  }
  compiledConfigCache.set(cacheKey, entry);
  return entry;
}

function isRealtimeRequest(ctx) {
  if (!ctx) return false;
  if (ctx.format === "openai_realtime") return true;
  if (typeof ctx.path === "string") {
    const p = ctx.path.split("?")[0];
    if (p === "/v1/realtime" || p.endsWith("/realtime")) return true;
  }
  return false;
}

// Returns true if tools are declared, false if tool absence is confirmed, or null if unknown
// (e.g. Realtime client events where the host strips session.tools before ingress).
function requestHasToolDeclarations(body, ctx) {
  if (!isObject(body)) return isRealtimeRequest(ctx) ? null : false;
  if (Array.isArray(body.tools) && body.tools.length > 0) return true;
  if (isObject(body.tools) && Object.keys(body.tools).length > 0) return true;
  if (Array.isArray(body.functions) && body.functions.length > 0) return true;
  if (Array.isArray(body.mcp_servers) && body.mcp_servers.length > 0) return true;
  if (Array.isArray(body.messages)) {
    for (let i = 0; i < body.messages.length; i++) {
      const m = body.messages[i];
      if (isObject(m) && Array.isArray(m.tools) && m.tools.length > 0) return true;
    }
  }
  return isRealtimeRequest(ctx) ? null : false;
}

function needsLoweredVariants(rules, comboRules) {
  for (let i = 0; i < rules.length; i++) {
    if (!rules[i].regex && !rules[i].caseSensitive) return true;
  }
  for (let i = 0; i < comboRules.length; i++) {
    const groups = comboRules[i].groups;
    for (let g = 0; g < groups.length; g++) {
      const matchers = groups[g].matchers;
      for (let m = 0; m < matchers.length; m++) {
        if (!matchers[m].regex && !matchers[m].caseSensitive) return true;
      }
    }
    const excludes = comboRules[i].excludes;
    if (excludes) {
      for (let e = 0; e < excludes.length; e++) {
        if (!excludes[e].regex && !excludes[e].caseSensitive) return true;
      }
    }
  }
  return false;
}

function matcherMatchesVariant(matcher, text, lowered) {
  if (matcher.regex) return matcher.regex.test(text);
  return (matcher.caseSensitive ? text : lowered).includes(matcher.keyword);
}

function matcherMatchesPrepared(matcher, preparedEntry) {
  const variants = preparedEntry.variants;
  const lowered = preparedEntry.lowered;
  for (let i = 0; i < variants.length; i++) {
    if (matcherMatchesVariant(matcher, variants[i], lowered ? lowered[i] : variants[i])) return true;
  }
  return false;
}

function prepareEntries(entries, normalize, computeLowered) {
  const prepared = [];
  for (let i = 0; i < entries.length; i++) {
    const entry = entries[i];
    const shouldNormEntry = normalize && (entry.scope !== "tools" || entry.text.length <= TOOLS_NORMALIZE_MAX_CHARS);
    const variants = buildTextVariants(entry.text, shouldNormEntry);
    const lowered = computeLowered ? variants.map((v) => v.toLowerCase()) : null;
    prepared.push({ scope: entry.scope, variants: variants, lowered: lowered });
  }
  return prepared;
}

const BASE_SCOPES = ["system", "user", "assistant", "tools"];

// buildLiteralBuckets collects required prefilter literals per disjoint base
// scope ("system", "user", "assistant", "tools") and caseSensitivity so
// overlapping rule scopes (e.g. no_tools + system_user + all) scan each base
// scope's text AT MOST ONCE via utils.matchLiterals.
function buildLiteralBuckets(rules, comboRules) {
  const buckets = Object.create(null);
  const addToScope = (baseScope, cs, lits) => {
    const bKey = baseScope + (cs ? "\u00001" : "\u00000");
    let bucket = buckets[bKey];
    if (!bucket) {
      bucket = { list: [], set: new Set(), bytes: 0, overflow: false };
      buckets[bKey] = bucket;
    }
    if (bucket.overflow) return;
    for (let i = 0; i < lits.length; i++) {
      const lit = lits[i];
      if (!lit || bucket.set.has(lit)) continue;
      if (bucket.list.length >= AC_PREFILTER_MAX_LITERALS || bucket.bytes + lit.length * 3 > 250000) {
        bucket.overflow = true;
        return;
      }
      bucket.set.add(lit);
      bucket.list.push(lit);
      bucket.bytes += lit.length * 3;
    }
  };
  const addMatcher = (matcher, scopes) => {
    const cs = matcher.caseSensitive === true;
    const lits = matcher.regex ? matcher.reqLiterals : matcher.keyword ? [matcher.keyword] : null;
    if (!lits || lits.length === 0) return;
    const targets = scopes || BASE_SCOPES;
    for (let i = 0; i < targets.length; i++) {
      addToScope(targets[i], cs, lits);
    }
  };
  for (let i = 0; i < rules.length; i++) {
    addMatcher(rules[i], rules[i].scopes);
  }
  for (let i = 0; i < comboRules.length; i++) {
    const combo = comboRules[i];
    for (let g = 0; g < combo.groups.length; g++) {
      const matchers = combo.groups[g].matchers;
      for (let m = 0; m < matchers.length; m++) {
        addMatcher(matchers[m], combo.scopes);
      }
    }
    if (combo.excludes) {
      for (let e = 0; e < combo.excludes.length; e++) {
        addMatcher(combo.excludes[e], combo.scopes);
      }
    }
  }
  const out = Object.create(null);
  for (const k in buckets) {
    const b = buckets[k];
    if (!b.overflow && b.list.length >= AC_PREFILTER_MIN_LITERALS) {
      out[k] = b.list;
    }
  }
  return out;
}

// makeScopeIndex lazily caches concatenated text and single-pass Aho-Corasick
// literal hits per disjoint base scope so system/user/assistant/tools text is
// never joined, lowercased, or scanned more than once across rules & combos.
function makeScopeIndex(prepared, literalBuckets) {
  const byScope = Object.create(null);
  const presentScopes = [];
  for (let i = 0; i < prepared.length; i++) {
    const entry = prepared[i];
    let list = byScope[entry.scope];
    if (!list) {
      list = [];
      byScope[entry.scope] = list;
      presentScopes.push(entry.scope);
    }
    for (let v = 0; v < entry.variants.length; v++) {
      list.push(entry.variants[v]);
    }
  }
  const rawCache = Object.create(null);
  const lowCache = Object.create(null);
  const acCache = Object.create(null);
  const hasNativeMatchLiterals = typeof utils !== "undefined" && typeof utils.matchLiterals === "function";

  const getBaseRaw = (baseScope) => {
    if (baseScope in rawCache) return rawCache[baseScope];
    const list = byScope[baseScope];
    const text = list && list.length > 0 ? list.join("\n") : "";
    rawCache[baseScope] = text;
    return text;
  };

  const getBaseText = (baseScope, caseSensitive) => {
    if (caseSensitive) return getBaseRaw(baseScope);
    if (baseScope in lowCache) return lowCache[baseScope];
    const raw = getBaseRaw(baseScope);
    const low = raw === "" ? "" : raw.toLowerCase();
    lowCache[baseScope] = low;
    return low;
  };

  const getBaseACSet = (baseScope, caseSensitive) => {
    if (!hasNativeMatchLiterals || !literalBuckets) return null;
    const bKey = baseScope + (caseSensitive ? "\u00001" : "\u00000");
    if (bKey in acCache) return acCache[bKey];
    const bucketLits = literalBuckets[bKey];
    if (!bucketLits) {
      acCache[bKey] = null;
      return null;
    }
    // For case-insensitive buckets, scan the JS-lowercased scope text with
    // caseSensitive: true so Go's strings.ToLower never diverges from JS's
    // String.prototype.toLowerCase() (e.g. Turkish İ -> "i\u0307" vs "i").
    const scanText = getBaseText(baseScope, caseSensitive);
    if (scanText === "") {
      const empty = new Set();
      acCache[bKey] = empty;
      return empty;
    }
    const found = utils.matchLiterals(bucketLits, scanText, { caseSensitive: true });
    // If the host hit its match cap, fall back to direct substring checks so
    // no literal past the cap can ever be missed.
    if (found.length >= AC_PREFILTER_MATCH_LIMIT) {
      acCache[bKey] = null;
      return null;
    }
    const hitSet = new Set(found);
    acCache[bKey] = hitSet;
    return hitSet;
  };

  return {
    hasAnyLiteral: function (lits, scopes, _scopeKey, caseSensitive) {
      const targets = scopes || presentScopes;
      for (let t = 0; t < targets.length; t++) {
        const s = targets[t];
        if (!(s in byScope)) continue;
        const acSet = getBaseACSet(s, caseSensitive);
        if (acSet !== null) {
          if (acSet.size === 0) continue;
          for (let i = 0; i < lits.length; i++) {
            if (acSet.has(lits[i])) return true;
          }
          continue;
        }
        const text = getBaseText(s, caseSensitive);
        if (text === "") continue;
        for (let i = 0; i < lits.length; i++) {
          if (text.includes(lits[i])) return true;
        }
      }
      return false;
    },
  };
}

function matcherPassesPrefilter(matcher, scopes, scopeKey, scopeIndex) {
  if (!scopeIndex) return true;
  if (matcher.regex) {
    const lits = matcher.reqLiterals;
    if (!lits) return true;
    return scopeIndex.hasAnyLiteral(lits, scopes, scopeKey, matcher.caseSensitive);
  }
  return scopeIndex.hasAnyLiteral([matcher.keyword], scopes, scopeKey, matcher.caseSensitive);
}

function comboMatches(combo, prepared, hasTools, getScopeText) {
  // requireNoTools requires positively confirmed absence of tool declarations
  // (hasTools === false). In hooks like reply where request tools are unknown
  // (hasTools === null), never assume toolless and never override ingress exemption.
  if (combo.requireNoTools && hasTools !== false) return false;
  for (let g = 0; g < combo.groups.length; g++) {
    const group = combo.groups[g];
    let groupHits = 0;
    for (let m = 0; m < group.matchers.length; m++) {
      const matcher = group.matchers[m];
      if (!matcherPassesPrefilter(matcher, combo.scopes, combo.scopeKey, getScopeText)) {
        continue;
      }
      let hit = false;
      for (let i = 0; i < prepared.length; i++) {
        if (!scopeMatches(combo.scopes, prepared[i].scope)) continue;
        if (matcherMatchesPrepared(matcher, prepared[i])) {
          hit = true;
          break;
        }
      }
      if (hit) {
        groupHits++;
        if (groupHits >= group.minHits) break;
      }
    }
    if (groupHits < group.minHits) return false;
  }
  if (combo.excludes && combo.excludes.length > 0) {
    for (let e = 0; e < combo.excludes.length; e++) {
      const matcher = combo.excludes[e];
      if (!matcherPassesPrefilter(matcher, combo.scopes, combo.scopeKey, getScopeText)) {
        continue;
      }
      for (let i = 0; i < prepared.length; i++) {
        if (!scopeMatches(combo.scopes, prepared[i].scope)) continue;
        if (matcherMatchesPrepared(matcher, prepared[i])) return false;
      }
    }
  }
  return true;
}

// The keyword list stays in Go: a hook reads ctx.config.keywords as
// {count, longest}, and utils.keywords finds the words in a text.
function hasKeywords(config) {
  return isObject(config.keywords) && config.keywords.count > 0;
}

function shouldNormalize(config) {
  return config.normalizeObfuscation !== false;
}

function matchSingleRules(rules, prepared, getScopeText) {
  if (rules.length === 0 || prepared.length === 0) return "";
  for (let r = 0; r < rules.length; r++) {
    const rule = rules[r];
    if (!matcherPassesPrefilter(rule, rule.scopes, rule.scopeKey, getScopeText)) {
      continue;
    }
    for (let i = 0; i < prepared.length; i++) {
      if (!scopeMatches(rule.scopes, prepared[i].scope)) continue;
      if (matcherMatchesPrepared(rule, prepared[i])) return rule.id;
    }
  }
  return "";
}

function matchComboRules(comboRules, prepared, hasTools, getScopeText) {
  if (comboRules.length === 0 || prepared.length === 0) return "";
  for (const combo of comboRules) {
    if (comboMatches(combo, prepared, hasTools, getScopeText)) return combo.id;
  }
  return "";
}

function matchKeywords(config, prepared, normalize) {
  if (!hasKeywords(config) || prepared.length === 0) return "";
  const opts = { caseSensitive: config.keywordsCaseSensitive === true };
  const rawTexts = prepared.map((p) => p.variants[0]);
  if (utils.keywords("keywords", rawTexts.join("\n"), opts).length > 0) return "keywords";
  if (normalize) {
    const extraTexts = [];
    for (let i = 0; i < prepared.length; i++) {
      for (let v = 1; v < prepared[i].variants.length; v++) {
        extraTexts.push(prepared[i].variants[v]);
      }
    }
    if (extraTexts.length > 0 && utils.keywords("keywords", extraTexts.join("\n"), opts).length > 0) {
      return "keywords";
    }
  }
  return "";
}

function firstMatchPrepared(config, rules, comboRules, prepared, normalize, hasTools, literalBuckets) {
  const scopeIndex = makeScopeIndex(prepared, literalBuckets);
  let ruleId = matchSingleRules(rules, prepared, scopeIndex);
  if (ruleId === "") ruleId = matchComboRules(comboRules, prepared, hasTools, scopeIndex);
  if (ruleId === "") ruleId = matchKeywords(config, prepared, normalize);
  return ruleId;
}

// The text of the request's documents: text, PDF and DOCX files, as far as
// the host reads them. Images, and files the request only names by id or
// URL, are not read. Each document inherits its semantic scope from its JSON
// Pointer path in req.body.
function attachmentEntries(body) {
  const entries = [];
  for (const attachment of utils.attachments()) {
    if (!attachment.ref || attachment.kind !== "document") continue;
    const read = utils.mediaText(attachment.ref);
    if (read && typeof read.text === "string") {
      pushText(entries, read.text, resolveAttachmentScope(body, attachment.path));
    }
  }
  return entries;
}

// check reads the attachments only when the body text passed, and only when
// asked: at ingress. When attachments are present, comboRules evaluate across
// the merged body + attachment entries so signals split between prompt text
// and attached documents are caught as one request.
function comboRulesHaveExcludes(comboRules) {
  for (let i = 0; i < comboRules.length; i++) {
    if (comboRules[i].excludes && comboRules[i].excludes.length > 0) return true;
  }
  return false;
}

function check(ctx, req, attachments) {
  const config = ctx.config || {};
  const compiled = getCompiledConfig(config);
  const rules = compiled.rules;
  const comboRules = compiled.comboRules;
  if (rules.length === 0 && comboRules.length === 0 && !hasKeywords(config)) return { action: "continue" };
  const normalize = shouldNormalize(config);
  const computeLowered = compiled.computeLowered;
  const hasTools = requestHasToolDeclarations(req.body, ctx);
  const bodyPrepared = prepareEntries(collectScopedTexts(req.body, ctx.format), normalize, computeLowered);
  const bodyScopeIndex = makeScopeIndex(bodyPrepared, compiled.literalBuckets);

  // Single rules have no excludeSignal and can short-circuit immediately on body.
  let ruleId = matchSingleRules(rules, bodyPrepared, bodyScopeIndex);
  let attPrepared = null;
  const loadAttachments = () => {
    if (attPrepared === null) {
      attPrepared = prepareEntries(attachmentEntries(req.body), normalize, computeLowered);
    }
    return attPrepared;
  };

  if (ruleId === "" && comboRules.length > 0) {
    let comboHit = matchComboRules(comboRules, bodyPrepared, hasTools, bodyScopeIndex);
    // If a combo with excludeSignal matched body, check same-scope document attachments
    // (at BOTH ingress and egress) before finalizing so an attachment exemption is honored.
    if (comboHit !== "" && comboRulesHaveExcludes(comboRules)) {
      const att = loadAttachments();
      if (att.length > 0) {
        const merged = bodyPrepared.concat(att);
        comboHit = matchComboRules(comboRules, merged, hasTools, makeScopeIndex(merged, compiled.literalBuckets));
      }
    }
    ruleId = comboHit;
  }

  if (ruleId === "") {
    ruleId = matchKeywords(config, bodyPrepared, normalize);
  }

  if (ruleId === "" && attachments) {
    const att = loadAttachments();
    if (att.length > 0) {
      ruleId = matchSingleRules(rules, att, makeScopeIndex(att, compiled.literalBuckets));
      if (ruleId === "" && comboRules.length > 0) {
        const merged = bodyPrepared.concat(att);
        ruleId = matchComboRules(comboRules, merged, hasTools, makeScopeIndex(merged, compiled.literalBuckets));
      }
      if (ruleId === "") {
        ruleId = matchKeywords(config, att, normalize);
      }
    }
  }
  if (ruleId === "") return { action: "continue" };
  const result = { action: "reject", code: "request_filtered", ruleId: ruleId };
  if (config.message) result.message = config.message;
  return result;
}

// Runs when an instance is saved, so a rule that cannot compile is refused
// there instead of failing every request.
export function validateConfig(config) {
  compileRules(config || {});
  compileComboRules(config || {});
}

export function ingress(ctx, req) {
  return check(ctx, req, true);
}

// The final body may carry text added after ingress, such as a channel's
// parameter override. Attachments are as ingress read them.
export function egress(ctx, req) {
  if (ctx.config && ctx.config.checkEgress === false) return { action: "continue" };
  return check(ctx, req, false);
}

// A regular expression can match text of any length; a stream holds back
// this much text for it.
const REGEX_HOLD = 256;

// A stream holds back enough text for the longest keyword to be found when
// it is split across two chunks.
function replyHold(config, rules, comboRules) {
  let hold = hasKeywords(config) ? config.keywords.longest - 1 : 0;
  for (const rule of rules) hold = Math.max(hold, rule.regex ? REGEX_HOLD : rule.keyword.length - 1);
  if (comboRules.length > 0) hold = Math.max(hold, REGEX_HOLD);
  return hold;
}

// With replies checked, a reply that matches a rule or the keyword list is
// stopped.
export function reply(ctx, res) {
  const config = ctx.config || {};
  if (config.replies !== true) return { action: "pass" };
  const compiled = getCompiledConfig(config);
  // Only rules/combos whose scope includes "assistant" (and without requireNoTools, since
  // request tool presence is unknown in reply()) can ever match a reply. Omit ineligible
  // rules from both matching and stream hold calculation so replies are not unnecessarily held.
  const replyRules = compiled.replyRules;
  const replyCombos = compiled.replyCombos;
  if (replyRules.length === 0 && replyCombos.length === 0 && !hasKeywords(config)) return { action: "pass" };
  const normalize = shouldNormalize(config);
  const computeLowered = compiled.computeLowered;
  for (const output of res.outputs) {
    if (output.text === "") continue;
    const prepared = prepareEntries([{ text: output.text, scope: "assistant" }], normalize, computeLowered);
    const ruleId = firstMatchPrepared(config, replyRules, replyCombos, prepared, normalize, null, compiled.replyLiteralBuckets);
    if (ruleId === "") continue;
    const result = { action: "stop", code: "request_filtered", findings: [{ rule: ruleId, count: 1 }] };
    if (config.message) result.message = config.message;
    return result;
  }
  return { action: "continue", hold: res.stream ? replyHold(config, replyRules, replyCombos) : 0 };
}
