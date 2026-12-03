import type { ReactNode } from "react";

const REGIONAL_FLAG_RE = /\uD83C([\uDDE6-\uDDFF])\uD83C([\uDDE6-\uDDFF])/g;

const REGION_LABELS: Record<string, string> = {
  HK: "香港",
  TW: "台湾",
  JP: "日本",
  SG: "新加坡",
  US: "美国",
  KR: "韩国",
  GB: "英国",
  DE: "德国",
  FR: "法国",
  NL: "荷兰",
  CA: "加拿大",
  AU: "澳大利亚",
  IN: "印度",
  RU: "俄罗斯",
  TR: "土耳其",
  AR: "阿根廷",
  VN: "越南",
  TH: "泰国",
  MY: "马来西亚",
  PH: "菲律宾",
  ID: "印度尼西亚",
  BR: "巴西",
  CH: "瑞士",
  SE: "瑞典",
  IT: "意大利",
  ES: "西班牙",
  PL: "波兰",
  AE: "阿联酋",
  IE: "爱尔兰",
  FI: "芬兰",
  NO: "挪威",
  UA: "乌克兰",
  ZA: "南非",
  MX: "墨西哥",
  NZ: "新西兰",
  CL: "智利",
  MO: "澳门",
  CN: "中国",
};

const KEYWORD_RULES: Array<[RegExp, string]> = [
  [/香港|香江|\bHK\b|hong\s*kong/i, "HK"],
  [/台湾|台灣|台北|高雄|彰化|\bTW\b|taiwan|taipei/i, "TW"],
  [/日本|东京|東京|大阪|埼玉|名古屋|京都|\bJP\b|japan|tokyo|osaka/i, "JP"],
  [/新加坡|狮城|獅城|\bSG\b|singapore/i, "SG"],
  [/美国|美國|洛杉矶|硅谷|圣何塞|西雅图|纽约|芝加哥|达拉斯|凤凰城|波特兰|迈阿密|弗吉尼亚|俄勒冈|\bUS\b|\bUSA\b|united\s*states|america|los\s*angeles|san\s*jose|silicon|seattle|new\s*york/i, "US"],
  [/韩国|韓國|首尔|春川|\bKR\b|korea|seoul/i, "KR"],
  [/英国|英國|伦敦|\bUK\b|\bGB\b|britain|london|england/i, "GB"],
  [/德国|德國|法兰克福|\bDE\b|germany|frankfurt|berlin/i, "DE"],
  [/法国|法國|巴黎|\bFR\b|france|paris/i, "FR"],
  [/荷兰|荷蘭|阿姆斯特丹|\bNL\b|netherlands|amsterdam/i, "NL"],
  [/加拿大|多伦多|温哥华|蒙特利尔|\bCA\b|canada|toronto|vancouver/i, "CA"],
  [/澳大利亚|澳洲|悉尼|墨尔本|\bAU\b|australia|sydney/i, "AU"],
  [/印度|孟买|班加罗尔|\bIN\b|india|mumbai/i, "IN"],
  [/俄罗斯|俄羅斯|莫斯科|伯力|\bRU\b|russia|moscow/i, "RU"],
  [/土耳其|伊斯坦布尔|\bTR\b|turkey|istanbul/i, "TR"],
  [/阿根廷|布宜诺斯艾利斯|\bAR\b|argentina/i, "AR"],
  [/越南|胡志明|河内|\bVN\b|vietnam/i, "VN"],
  [/泰国|泰國|曼谷|\bTH\b|thailand|bangkok/i, "TH"],
  [/马来西亚|馬來西亞|吉隆坡|\bMY\b|malaysia/i, "MY"],
  [/菲律宾|菲律賓|马尼拉|\bPH\b|philippines/i, "PH"],
  [/印尼|印度尼西亚|雅加达|\bID\b|indonesia|jakarta/i, "ID"],
  [/巴西|圣保罗|\bBR\b|brazil/i, "BR"],
  [/瑞士|苏黎世|\bCH\b|switzerland|zurich/i, "CH"],
  [/瑞典|斯德哥尔摩|\bSE\b|sweden/i, "SE"],
  [/意大利|米兰|罗马|\bIT\b|italy|milan/i, "IT"],
  [/西班牙|马德里|\bES\b|spain|madrid/i, "ES"],
  [/波兰|华沙|\bPL\b|poland/i, "PL"],
  [/阿联酋|迪拜|\bAE\b|dubai|uae/i, "AE"],
  [/爱尔兰|都柏林|\bIE\b|ireland|dublin/i, "IE"],
  [/芬兰|赫尔辛基|\bFI\b|finland/i, "FI"],
  [/挪威|奥斯陆|\bNO\b|norway/i, "NO"],
  [/乌克兰|基辅|\bUA\b|ukraine/i, "UA"],
  [/南非|约翰内斯堡|\bZA\b|south\s*africa/i, "ZA"],
  [/墨西哥|\bMX\b|mexico/i, "MX"],
  [/新西兰|奥克兰|\bNZ\b|new\s*zealand/i, "NZ"],
  [/智利|\bCL\b|chile/i, "CL"],
  [/澳门|澳門|\bMO\b|macau/i, "MO"],
  [/中国|中國|\bCN\b|china/i, "CN"],
];

export function extractCountryCode(name: string): string {
  if (!name) return "";
  REGIONAL_FLAG_RE.lastIndex = 0;
  const match = REGIONAL_FLAG_RE.exec(name);
  if (match) {
    const a = match[1].charCodeAt(0) - 0xdde6 + 65;
    const b = match[2].charCodeAt(0) - 0xdde6 + 65;
    const code = String.fromCharCode(a, b);
    if (code === "UK") return "GB";
    return code;
  }
  for (const [re, code] of KEYWORD_RULES) {
    if (re.test(name)) return code;
  }
  return "";
}

export function stripFlagEmoji(name: string): string {
  if (!name) return "";
  return name.replace(REGIONAL_FLAG_RE, "").replace(/^\s+/, "").replace(/\s{2,}/g, " ").trim();
}

export function regionDisplayName(code: string): string {
  return REGION_LABELS[code] || code || "其他地区";
}

export interface NodeMultiplier {
  value: number;
  label: string;
}

export function formatMultiplierLabel(val: number): string {
  if (!Number.isFinite(val) || val <= 0) return "1x";
  const rounded = Math.round(val * 1000) / 1000;
  return `${rounded}x`;
}

export function extractMultiplier(name: string): NodeMultiplier {
  if (!name) return { value: 1, label: "1x" };
  const patterns = [
    /(?:^|[\s|/\-_([【（])(\d+(?:\.\d+)?)\s*倍(?:$|[\s|/\-_)\]】）])/i,
    /(\d+(?:\.\d+)?)\s*倍/i,
    /(?:^|[\s|/\-_([【（])[x×]\s*(\d+(?:\.\d+)?)(?:$|[\s|/\-_)\]】）])/i,
    /(?:^|[\s|/\-_([【（])(\d+(?:\.\d+)?)\s*[x×](?:$|[\s|/\-_)\]】）])/i,
  ];
  for (const re of patterns) {
    const m = name.match(re);
    if (m && m[1]) {
      const n = Number(m[1]);
      if (Number.isFinite(n) && n > 0 && n <= 100) {
        return { value: n, label: formatMultiplierLabel(n) };
      }
    }
  }
  return { value: 1, label: "1x" };
}

export function shortenCoreVersion(raw?: string): string {
  if (!raw) return "Mihomo";
  const m = raw.match(/v\d+\.\d+(?:\.\d+)?(?:-[\w.]+)?/i);
  if (m) return `Mihomo ${m[0]}`;
  return raw.split(/\s+/).slice(0, 3).join(" ");
}

function renderFlagBody(code: string): ReactNode {
  switch (code) {
    case "JP":
      return (
        <>
          <rect width="24" height="16" fill="#FFFFFF" />
          <circle cx="12" cy="8" r="4.5" fill="#BC002D" />
        </>
      );
    case "SG":
      return (
        <>
          <rect width="24" height="8" fill="#EF3340" />
          <rect y="8" width="24" height="8" fill="#FFFFFF" />
          <circle cx="6.2" cy="4.2" r="2.6" fill="#FFFFFF" />
          <circle cx="7.2" cy="4.2" r="2.2" fill="#EF3340" />
          <circle cx="8.6" cy="3.1" r="0.55" fill="#FFFFFF" />
          <circle cx="9.8" cy="3.8" r="0.55" fill="#FFFFFF" />
          <circle cx="9.4" cy="5.1" r="0.55" fill="#FFFFFF" />
          <circle cx="8.0" cy="5.1" r="0.55" fill="#FFFFFF" />
          <circle cx="7.6" cy="3.8" r="0.55" fill="#FFFFFF" />
        </>
      );
    case "US":
      return (
        <>
          <rect width="24" height="16" fill="#FFFFFF" />
          <rect y="0" width="24" height="1.35" fill="#B22234" />
          <rect y="2.65" width="24" height="1.35" fill="#B22234" />
          <rect y="5.3" width="24" height="1.35" fill="#B22234" />
          <rect y="7.95" width="24" height="1.35" fill="#B22234" />
          <rect y="10.6" width="24" height="1.35" fill="#B22234" />
          <rect y="13.25" width="24" height="1.35" fill="#B22234" />
          <rect y="14.7" width="24" height="1.3" fill="#B22234" />
          <rect width="10.6" height="8.6" fill="#3C3B6E" />
          <circle cx="2.2" cy="2.1" r="0.6" fill="#FFFFFF" />
          <circle cx="5.2" cy="2.1" r="0.6" fill="#FFFFFF" />
          <circle cx="8.2" cy="2.1" r="0.6" fill="#FFFFFF" />
          <circle cx="3.7" cy="4.3" r="0.6" fill="#FFFFFF" />
          <circle cx="6.7" cy="4.3" r="0.6" fill="#FFFFFF" />
          <circle cx="2.2" cy="6.5" r="0.6" fill="#FFFFFF" />
          <circle cx="5.2" cy="6.5" r="0.6" fill="#FFFFFF" />
          <circle cx="8.2" cy="6.5" r="0.6" fill="#FFFFFF" />
        </>
      );
    case "HK":
      return (
        <>
          <rect width="24" height="16" fill="#DE2910" />
          <g fill="#FFFFFF" transform="translate(12 8)">
            <ellipse rx="1.4" ry="3.2" transform="rotate(0) translate(0 -2.1)" />
            <ellipse rx="1.4" ry="3.2" transform="rotate(72) translate(0 -2.1)" />
            <ellipse rx="1.4" ry="3.2" transform="rotate(144) translate(0 -2.1)" />
            <ellipse rx="1.4" ry="3.2" transform="rotate(216) translate(0 -2.1)" />
            <ellipse rx="1.4" ry="3.2" transform="rotate(288) translate(0 -2.1)" />
          </g>
        </>
      );
    case "TW":
      return (
        <>
          <rect width="24" height="16" fill="#FE0000" />
          <rect width="12" height="8.5" fill="#000095" />
          <circle cx="6" cy="4.25" r="2.2" fill="#FFFFFF" />
          <circle cx="6" cy="4.25" r="1.4" fill="#000095" />
          <circle cx="6" cy="4.25" r="1.0" fill="#FFFFFF" />
        </>
      );
    case "KR":
      return (
        <>
          <rect width="24" height="16" fill="#FFFFFF" />
          <path d="M12 4.2 A3.8 3.8 0 0 1 12 11.8 A1.9 1.9 0 0 1 12 8 A1.9 1.9 0 0 0 12 4.2 Z" fill="#CD2E3A" />
          <path d="M12 11.8 A3.8 3.8 0 0 1 12 4.2 A1.9 1.9 0 0 1 12 8 A1.9 1.9 0 0 0 12 11.8 Z" fill="#0047A0" />
          <path d="M4.2 5.2 L6.5 3.1 M4.9 6 L7.2 3.9 M17.5 3.1 L19.8 5.2 M16.8 3.9 L19.1 6 M4.2 10.8 L6.5 12.9 M4.9 10 L7.2 12.1 M17.5 12.9 L19.8 10.8 M16.8 12.1 L19.1 10" stroke="#111111" strokeWidth="0.9" />
        </>
      );
    case "GB":
      return (
        <>
          <rect width="24" height="16" fill="#012169" />
          <path d="M0 0 L24 16 M24 0 L0 16" stroke="#FFFFFF" strokeWidth="3.2" />
          <path d="M0 0 L24 16 M24 0 L0 16" stroke="#C8102E" strokeWidth="1.5" />
          <path d="M12 0 V16 M0 8 H24" stroke="#FFFFFF" strokeWidth="4.6" />
          <path d="M12 0 V16 M0 8 H24" stroke="#C8102E" strokeWidth="2.6" />
        </>
      );
    case "DE":
      return (
        <>
          <rect width="24" height="5.33" fill="#111111" />
          <rect y="5.33" width="24" height="5.34" fill="#DD0000" />
          <rect y="10.67" width="24" height="5.33" fill="#FFCE00" />
        </>
      );
    case "FR":
      return (
        <>
          <rect width="8" height="16" fill="#002395" />
          <rect x="8" width="8" height="16" fill="#FFFFFF" />
          <rect x="16" width="8" height="16" fill="#ED2939" />
        </>
      );
    case "NL":
      return (
        <>
          <rect width="24" height="5.33" fill="#AE1C28" />
          <rect y="5.33" width="24" height="5.34" fill="#FFFFFF" />
          <rect y="10.67" width="24" height="5.33" fill="#21468B" />
        </>
      );
    case "CA":
      return (
        <>
          <rect width="24" height="16" fill="#FFFFFF" />
          <rect width="6" height="16" fill="#D80621" />
          <rect x="18" width="6" height="16" fill="#D80621" />
          <path d="M12 3.6 L13.1 6.4 L15.2 5.7 L14.3 8.1 L15.8 9.2 L12.7 10.1 L12.5 12.6 H11.5 L11.3 10.1 L8.2 9.2 L9.7 8.1 L8.8 5.7 L10.9 6.4 Z" fill="#D80621" />
        </>
      );
    case "AU":
    case "NZ":
      return (
        <>
          <rect width="24" height="16" fill="#012169" />
          <path d="M0 0 L10 7 M10 0 L0 7" stroke="#FFFFFF" strokeWidth="1.6" />
          <path d="M5 0 V7 M0 3.5 H10" stroke="#FFFFFF" strokeWidth="2.4" />
          <path d="M5 0 V7 M0 3.5 H10" stroke="#C8102E" strokeWidth="1.2" />
          <circle cx="17.5" cy="4.2" r="0.9" fill={code === "NZ" ? "#EF4444" : "#FFFFFF"} />
          <circle cx="20.2" cy="7.3" r="0.9" fill={code === "NZ" ? "#EF4444" : "#FFFFFF"} />
          <circle cx="15.2" cy="8.4" r="0.9" fill={code === "NZ" ? "#EF4444" : "#FFFFFF"} />
          <circle cx="17.8" cy="11.8" r="1.1" fill={code === "NZ" ? "#EF4444" : "#FFFFFF"} />
        </>
      );
    case "IN":
      return (
        <>
          <rect width="24" height="5.33" fill="#FF9933" />
          <rect y="5.33" width="24" height="5.34" fill="#FFFFFF" />
          <rect y="10.67" width="24" height="5.33" fill="#138808" />
          <circle cx="12" cy="8" r="1.9" fill="none" stroke="#000080" strokeWidth="0.8" />
        </>
      );
    case "RU":
      return (
        <>
          <rect width="24" height="5.33" fill="#FFFFFF" />
          <rect y="5.33" width="24" height="5.34" fill="#0039A6" />
          <rect y="10.67" width="24" height="5.33" fill="#D52B1E" />
        </>
      );
    case "TR":
      return (
        <>
          <rect width="24" height="16" fill="#E30A17" />
          <circle cx="9.6" cy="8" r="3.8" fill="#FFFFFF" />
          <circle cx="10.8" cy="8" r="3.0" fill="#E30A17" />
          <circle cx="14.5" cy="8" r="1.2" fill="#FFFFFF" />
        </>
      );
    case "AR":
      return (
        <>
          <rect width="24" height="5.33" fill="#74ACDF" />
          <rect y="5.33" width="24" height="5.34" fill="#FFFFFF" />
          <rect y="10.67" width="24" height="5.33" fill="#74ACDF" />
          <circle cx="12" cy="8" r="1.8" fill="#F6B40E" />
        </>
      );
    case "VN":
      return (
        <>
          <rect width="24" height="16" fill="#DA251D" />
          <polygon points="12,4 13.1,7.1 16.4,7.1 13.7,9.1 14.7,12.2 12,10.3 9.3,12.2 10.3,9.1 7.6,7.1 10.9,7.1" fill="#FFFF00" />
        </>
      );
    case "TH":
      return (
        <>
          <rect width="24" height="2.6" fill="#A51931" />
          <rect y="2.6" width="24" height="2.6" fill="#FFFFFF" />
          <rect y="5.2" width="24" height="5.6" fill="#2D2A4A" />
          <rect y="10.8" width="24" height="2.6" fill="#FFFFFF" />
          <rect y="13.4" width="24" height="2.6" fill="#A51931" />
        </>
      );
    case "MY":
      return (
        <>
          <rect width="24" height="16" fill="#FFFFFF" />
          <rect y="0" width="24" height="2.2" fill="#CC0001" />
          <rect y="4.4" width="24" height="2.2" fill="#CC0001" />
          <rect y="8.8" width="24" height="2.2" fill="#CC0001" />
          <rect y="13.2" width="24" height="2.8" fill="#CC0001" />
          <rect width="12" height="8.8" fill="#010066" />
          <circle cx="5.2" cy="4.4" r="2.4" fill="#FFCC00" />
          <circle cx="6.2" cy="4.4" r="2.0" fill="#010066" />
          <circle cx="8.6" cy="4.4" r="1.1" fill="#FFCC00" />
        </>
      );
    case "PH":
      return (
        <>
          <rect width="24" height="8" fill="#0038A8" />
          <rect y="8" width="24" height="8" fill="#CE1126" />
          <polygon points="0,0 10.5,8 0,16" fill="#FFFFFF" />
          <circle cx="3.8" cy="8" r="1.8" fill="#FCD116" />
        </>
      );
    case "ID":
      return (
        <>
          <rect width="24" height="8" fill="#CE1126" />
          <rect y="8" width="24" height="8" fill="#FFFFFF" />
        </>
      );
    case "PL":
      return (
        <>
          <rect width="24" height="8" fill="#FFFFFF" />
          <rect y="8" width="24" height="8" fill="#DC143C" />
        </>
      );
    case "BR":
      return (
        <>
          <rect width="24" height="16" fill="#009C3B" />
          <polygon points="12,2 21.5,8 12,14 2.5,8" fill="#FFDF00" />
          <circle cx="12" cy="8" r="3.1" fill="#002776" />
        </>
      );
    case "CH":
      return (
        <>
          <rect width="24" height="16" fill="#D52B1E" />
          <rect x="10.2" y="3.5" width="3.6" height="9" fill="#FFFFFF" />
          <rect x="7.5" y="6.2" width="9" height="3.6" fill="#FFFFFF" />
        </>
      );
    case "SE":
      return (
        <>
          <rect width="24" height="16" fill="#006AA7" />
          <rect x="7" width="3.2" height="16" fill="#FECC00" />
          <rect y="6.4" width="24" height="3.2" fill="#FECC00" />
        </>
      );
    case "FI":
      return (
        <>
          <rect width="24" height="16" fill="#FFFFFF" />
          <rect x="7" width="3.6" height="16" fill="#003580" />
          <rect y="6.2" width="24" height="3.6" fill="#003580" />
        </>
      );
    case "NO":
      return (
        <>
          <rect width="24" height="16" fill="#BA0C2F" />
          <rect x="6.5" width="4.4" height="16" fill="#FFFFFF" />
          <rect y="5.8" width="24" height="4.4" fill="#FFFFFF" />
          <rect x="7.5" width="2.4" height="16" fill="#00205B" />
          <rect y="6.8" width="24" height="2.4" fill="#00205B" />
        </>
      );
    case "IT":
      return (
        <>
          <rect width="8" height="16" fill="#009246" />
          <rect x="8" width="8" height="16" fill="#FFFFFF" />
          <rect x="16" width="8" height="16" fill="#CE2B37" />
        </>
      );
    case "IE":
      return (
        <>
          <rect width="8" height="16" fill="#169B62" />
          <rect x="8" width="8" height="16" fill="#FFFFFF" />
          <rect x="16" width="8" height="16" fill="#FF883E" />
        </>
      );
    case "ES":
      return (
        <>
          <rect width="24" height="4" fill="#AA151B" />
          <rect y="4" width="24" height="8" fill="#F1BF00" />
          <rect y="12" width="24" height="4" fill="#AA151B" />
        </>
      );
    case "UA":
      return (
        <>
          <rect width="24" height="8" fill="#005BBB" />
          <rect y="8" width="24" height="8" fill="#FFD500" />
        </>
      );
    case "AE":
      return (
        <>
          <rect width="24" height="5.33" fill="#00732F" />
          <rect y="5.33" width="24" height="5.34" fill="#FFFFFF" />
          <rect y="10.67" width="24" height="5.33" fill="#111111" />
          <rect width="6.5" height="16" fill="#FF0000" />
        </>
      );
    case "CN":
      return (
        <>
          <rect width="24" height="16" fill="#DE2910" />
          <polygon points="5.5,3 6.2,5.1 8.4,5.1 6.6,6.4 7.3,8.5 5.5,7.2 3.7,8.5 4.4,6.4 2.6,5.1 4.8,5.1" fill="#FFDE00" />
        </>
      );
    case "MX":
      return (
        <>
          <rect width="8" height="16" fill="#006847" />
          <rect x="8" width="8" height="16" fill="#FFFFFF" />
          <rect x="16" width="8" height="16" fill="#CE1126" />
          <circle cx="12" cy="8" r="1.6" fill="#8B5A2B" />
        </>
      );
    case "CL":
      return (
        <>
          <rect width="24" height="8" fill="#FFFFFF" />
          <rect y="8" width="24" height="8" fill="#D52B1E" />
          <rect width="8.5" height="8" fill="#0039A6" />
          <circle cx="4.25" cy="4" r="1.5" fill="#FFFFFF" />
        </>
      );
    case "ZA":
      return (
        <>
          <rect width="24" height="8" fill="#E03C31" />
          <rect y="8" width="24" height="8" fill="#001489" />
          <polygon points="0,0 10.5,8 0,16" fill="#007749" />
          <polygon points="0,3 6.5,8 0,13" fill="#111111" />
        </>
      );
    case "MO":
      return (
        <>
          <rect width="24" height="16" fill="#00785E" />
          <circle cx="12" cy="9.2" r="3" fill="#FFFFFF" />
        </>
      );
    default:
      return null;
  }
}

export function CountryFlag({
  code,
  size = "sm",
}: {
  code?: string;
  size?: "xs" | "sm" | "md";
}) {
  if (!code) return null;
  const upper = code.toUpperCase();
  const body = renderFlagBody(upper);
  const cls = `country-flag country-flag-${size}`;
  if (!body) {
    return (
      <span className={`${cls} country-flag-fallback`} aria-hidden="true">
        {upper}
      </span>
    );
  }
  return (
    <svg
      className={cls}
      viewBox="0 0 24 16"
      role="img"
      aria-label={regionDisplayName(upper)}
    >
      {body}
    </svg>
  );
}
