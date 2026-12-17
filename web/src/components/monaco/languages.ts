// Grammars (Monarch) and editing rules of the languages EasyOpen5GS edits
// beyond Monaco's own: freeDiameter, chrony, BIND's named.conf and zone
// files, INI-style files (systemd units, /etc/default), hosts, nftables and
// FRR. The language ids are the backend's (cfgformat.LanguageFor). Token
// names follow the theme (themes.ts): type = directive / key names,
// keyword.section = block names, string, number, keyword.bool = yes/no,
// constant, attribute = option words, comment.
import * as monaco from "monaco-editor";

const SECRET: monaco.languages.IMonarchLanguageRule = [/«secret:[^»]*»/, "variable.pv"];

// A double-quoted string, as a state ("string" pushes it).
const STRING_STATE: monaco.languages.IMonarchLanguageRule[] = [
  SECRET,
  [/[^"\\«]+/, "string"],
  [/\\./, "string.escape"],
  [/«/, "string"],
  [/"/, "string", "@pop"],
];

const CURLY = [{ open: "{", close: "}", token: "delimiter.curly" }];

/* ---------- freeDiameter (/etc/freeDiameter/*.conf) ---------- */

monaco.languages.register({ id: "freediameter", aliases: ["freeDiameter"] });
monaco.languages.setLanguageConfiguration("freediameter", {
  comments: { lineComment: "#" },
  brackets: [["{", "}"]],
  autoClosingPairs: [
    { open: "{", close: "}" },
    { open: '"', close: '"', notIn: ["string", "comment"] },
  ],
  surroundingPairs: [
    { open: "{", close: "}" },
    { open: '"', close: '"' },
  ],
  wordPattern: /[\w.-]+/,
});
monaco.languages.setMonarchTokensProvider("freediameter", {
  defaultToken: "",
  tokenPostfix: ".fd",
  brackets: CURLY,
  tokenizer: {
    // "Key = value;", "Flag;", "ConnectPeer = "id" { ConnectTo = "a"; No_TLS; };"
    root: [{ include: "@ws" }, [/[A-Za-z_][\w-]*/, { token: "type.directive", next: "@statement" }], [/[{}]/, "@brackets"], [/;/, "delimiter"]],
    statement: [
      { include: "@ws" },
      [/;/, "delimiter", "@pop"],
      [/\{/, { token: "@brackets", next: "@block" }],
      [/\}/, "@brackets"],
      [/=/, "operators"],
      { include: "@values" },
    ],
    block: [{ include: "@ws" }, [/\}/, { token: "@brackets", next: "@pop" }], [/;/, "delimiter"], [/[A-Za-z_][\w-]*/, { token: "type.param", next: "@param" }]],
    param: [{ include: "@ws" }, [/;/, "delimiter", "@pop"], [/(?=\})/, "", "@pop"], [/=/, "operators"], { include: "@values" }],
    values: [
      [/"/, "string", "@string"],
      SECRET,
      [/\d{1,3}(\.\d{1,3}){3}(?![\w.])/, "number"],
      [/(0x[0-9a-fA-F]+|\d+)(?![\w.])/, "number"],
      [/(Always|Never)(?![\w-])/, "keyword.bool"],
      [/[:,]/, "delimiter"],
      [/[A-Za-z_][\w.-]*/, "identifier"],
    ],
    string: STRING_STATE,
    ws: [
      [/[ \t\r\n]+/, ""],
      [/#.*$/, "comment"],
    ],
  },
});

/* ---------- chrony (/etc/chrony/*.conf, *.sources) ---------- */

const CHRONY_OPTIONS =
  /(iburst|burst|prefer|noselect|trust|require|nts|xleave|offline|auto_offline|minpoll|maxpoll|maxsources|key|port|ntsport|certset|maxdelay|maxdelayratio|maxdelaydevratio|maxdelayquant|mindelay|asymmetry|offset|minsamples|maxsamples|filter|minstratum|polltarget|presend|version|extfield|copy|refid|lock|poll|dpoll|rate|delay|stratum|precision|maxdispersion|maxlockage|pps|width|tai|local|interval|leak|all|rxcomp|txcomp|nocrossts|rxfilter|measurements|statistics|tracking|rtc|refclocks|tempcomp|selection|rawmeasurements|system|slew|step|ignore)(?![\w-])/;

monaco.languages.register({ id: "chrony", aliases: ["chrony"] });
monaco.languages.setLanguageConfiguration("chrony", {
  comments: { lineComment: "#" },
  autoClosingPairs: [{ open: '"', close: '"', notIn: ["string", "comment"] }],
  wordPattern: /[\w.-]+/,
});
monaco.languages.setMonarchTokensProvider("chrony", {
  defaultToken: "",
  tokenPostfix: ".chrony",
  tokenizer: {
    // "directive args…"; a line starting with # ! ; or % is a comment.
    root: [
      [/^\s*[#!;%].*$/, "comment"],
      [/^\s*[A-Za-z][\w-]*/, "type.directive"],
      [/\s+#.*$/, "comment"],
      [/\s+/, ""],
      SECRET,
      [/"([^"\\]|\\.)*"/, "string"],
      [CHRONY_OPTIONS, "attribute.option"],
      [/\d{1,3}(\.\d{1,3}){3}(\/\d+)?(?=\s|$)/, "number"],
      [/[0-9a-fA-F]*:[0-9a-fA-F:]+(\/\d+)?(?=\s|$)/, "number"],
      [/-?\d+(\.\d+)?([eE][-+]?\d+)?(?=\s|$)/, "number"],
      [/[^\s#"]+/, "identifier"],
    ],
  },
});

/* ---------- BIND: named.conf* ---------- */

const BIND_BLOCKS =
  /(options|zone|view|logging|acl|controls|key|server|channel|category|masters|primaries|remote-servers|parental-agents|statistics-channels|tls|http|dnssec-policy|trust-anchors|managed-keys|trusted-keys|key-store|plugin|dlz|dyndb|include)(?![\w-])/;

monaco.languages.register({ id: "bind", aliases: ["BIND", "named.conf"] });
monaco.languages.setLanguageConfiguration("bind", {
  comments: { lineComment: "//", blockComment: ["/*", "*/"] },
  brackets: [["{", "}"]],
  autoClosingPairs: [
    { open: "{", close: "}" },
    { open: '"', close: '"', notIn: ["string", "comment"] },
  ],
  surroundingPairs: [
    { open: "{", close: "}" },
    { open: '"', close: '"' },
  ],
  wordPattern: /[\w.!-]+/,
});
monaco.languages.setMonarchTokensProvider("bind", {
  defaultToken: "",
  tokenPostfix: ".bind",
  brackets: CURLY,
  tokenizer: {
    // A statement starts after ; { or }: its first word is a block or a statement name.
    root: [
      { include: "@ws" },
      [/[{}]/, "@brackets"],
      [/;/, "delimiter"],
      [/!/, "operators"],
      { include: "@atoms" },
      [BIND_BLOCKS, { token: "keyword.section", next: "@stmt" }],
      [/[A-Za-z][\w-]*/, { token: "type.statement", next: "@stmt" }],
    ],
    stmt: [
      { include: "@ws" },
      [/;/, "delimiter", "@pop"],
      [/\{/, "@brackets", "@pop"],
      [/\}/, "@brackets"],
      [/!/, "operators"],
      { include: "@atoms" },
      [
        /(port|tls|http|proxy|source|source-v6|dscp|in|IN|CH|HS|type|key|keys|allow|inet|unix|perm|owner|group|read-only|file|versions|size|severity|syslog|stderr|null|primary|secondary|master|slave|hint|forward|stub|static-stub|redirect|mirror|first|only)(?![\w-])/,
        "attribute",
      ],
      [/[A-Za-z_*][\w.*-]*/, "identifier"],
    ],
    atoms: [
      [/"/, "string", "@string"],
      SECRET,
      [/(yes|no|true|false)(?![\w-])/, "keyword.bool"],
      [/(any|none|localhost|localnets)(?![\w-])/, "constant"],
      [/\d{1,3}(\.\d{1,3}){3}(\/\d+)?(?![\w.])/, "number"],
      [/[0-9a-fA-F]*:[0-9a-fA-F:]*:[0-9a-fA-F:]*(\/\d+)?/, "number"],
      [/\d+[smhdwSMHDW%]?(?![\w.])/, "number"],
    ],
    string: STRING_STATE,
    ws: [
      [/[ \t\r\n]+/, ""],
      [/\/\*/, "comment", "@comment"],
      [/\/\/.*$/, "comment"],
      [/#.*$/, "comment"],
    ],
    comment: [
      [/[^*]+/, "comment"],
      [/\*\//, "comment", "@pop"],
      [/\*/, "comment"],
    ],
  },
});

/* ---------- DNS zone files (/etc/bind/db.*, *.zone) ---------- */

monaco.languages.register({ id: "dns", aliases: ["DNS zone"] });
monaco.languages.setLanguageConfiguration("dns", {
  comments: { lineComment: ";" },
  brackets: [["(", ")"]],
  autoClosingPairs: [
    { open: "(", close: ")" },
    { open: '"', close: '"', notIn: ["string", "comment"] },
  ],
  wordPattern: /[\w.@*-]+/,
});
monaco.languages.setMonarchTokensProvider("dns", {
  defaultToken: "",
  tokenPostfix: ".dns",
  ignoreCase: true,
  brackets: [{ open: "(", close: ")", token: "delimiter.parenthesis" }],
  rrtypes: [
    "A", "AAAA", "NS", "CNAME", "SOA", "PTR", "MX", "TXT", "SRV", "NAPTR", "CAA", "DS", "DNSKEY", "RRSIG", "NSEC", "NSEC3",
    "NSEC3PARAM", "TLSA", "SSHFP", "SPF", "HINFO", "DNAME", "LOC", "URI", "SVCB", "HTTPS", "AFSDB", "RP", "CERT", "KEY",
    "SIG", "APL", "OPENPGPKEY", "SMIMEA", "CDS", "CDNSKEY", "ZONEMD", "NULL", "WKS",
  ],
  classes: ["IN", "CH", "HS", "CS", "ANY"],
  tokenizer: {
    root: [
      [/;.*$/, "comment"],
      [/^\$(ORIGIN|TTL|INCLUDE|GENERATE)(?![\w])/, "meta.directive"],
      // The owner name starts in column 1.
      [/^[^\s;()"]+/, "entity.name"],
      [/[ \t]+/, ""],
      [/[()]/, "@brackets"],
      [/"/, "string", "@string"],
      SECRET,
      [/\d{1,3}(\.\d{1,3}){3}(?![\w.])/, "number"],
      [/[0-9a-f]*:[0-9a-f]*:[0-9a-f:.]*/, "number"],
      [/\d+([smhdw]\d*)*(?![\w.-])/, "number"],
      [/@(?![\w])/, "entity.name"],
      [/[\w*][\w.*-]*\.?/, { cases: { "@rrtypes": "type.rr", "@classes": "keyword.class", "@default": "identifier" } }],
    ],
    string: [
      [/[^"\\]+/, "string"],
      [/\\./, "string.escape"],
      [/"/, "string", "@pop"],
    ],
  },
});

/* ---------- INI-style: systemd units, /etc/default, my.cnf ---------- */

monaco.languages.register({ id: "ini", extensions: [".ini", ".conf", ".cnf"] });
monaco.languages.setLanguageConfiguration("ini", { comments: { lineComment: "#" } });
monaco.languages.setMonarchTokensProvider("ini", {
  tokenizer: {
    root: [
      [/^\s*[#;].*$/, "comment"],
      [/^\s*\[[^\]]*\]/, "keyword.section"],
      [/^\s*[\w.-]+(?=\s*=)/, "variable.core"],
      [/=/, "operator"],
      SECRET,
      [/"([^"\\]|\\.)*"/, "string"],
      [/\b\d+\b/, "number"],
      [/\b(yes|no|true|false|on|off)\b/i, "keyword.bool"],
    ],
  },
});

monaco.languages.register({ id: "hosts" });
monaco.languages.setLanguageConfiguration("hosts", { comments: { lineComment: "#" } });
monaco.languages.setMonarchTokensProvider("hosts", {
  tokenizer: {
    root: [
      [/#.*$/, "comment"],
      [/^\s*[0-9a-fA-F:.]+/, "number"],
      [/[\w.-]+/, "identifier"],
    ],
  },
});

monaco.languages.register({ id: "nftables" });
monaco.languages.setLanguageConfiguration("nftables", { comments: { lineComment: "#" }, brackets: [["{", "}"]] });
monaco.languages.setMonarchTokensProvider("nftables", {
  tokenizer: {
    root: [
      [/#.*$/, "comment"],
      [
        /\b(table|chain|set|map|type|hook|priority|policy|accept|drop|reject|counter|ct|state|iif|oif|iifname|oifname|ip|ip6|tcp|udp|dport|sport|saddr|daddr|meta|l4proto|define|include|flush|ruleset|inet|filter|input|output|forward|established|related|new|invalid|log|prefix|limit|rate)\b/,
        "keyword",
      ],
      [/"([^"\\]|\\.)*"/, "string"],
      [/\$[\w]+/, "variable.pv"],
      [/\b\d+(\.\d+){0,3}(\/\d+)?\b/, "number"],
    ],
  },
});

// FRR's configuration (frr.conf, the Dynamic routing Advanced snippet).
monaco.languages.register({ id: "frr" });
monaco.languages.setLanguageConfiguration("frr", { comments: { lineComment: "!" } });
monaco.languages.setMonarchTokensProvider("frr", {
  tokenizer: {
    root: [
      [/^\s*!.*$/, "comment"],
      SECRET,
      [/^\s*(router|interface|address-family|exit-address-family|exit|key chain|key|route-map|bfd|profile|peer|line|frr)\b/, "keyword.section"],
      [
        /\b(neighbor|network|redistribute|ip|ipv6|prefix-list|ospf|bgp|area|remote-as|description|password|permit|deny|match|set|seq|le|ge|maximum-prefix|timers|update-source|ebgp-multihop|graceful-restart|log|hostname|no|passive-interface|authentication|message-digest-key|key-string|cryptographic-algorithm|cost|hello-interval|dead-interval|mtu-ignore|max-metric|router-id|activate|soft-reconfiguration|inbound|shutdown)\b/,
        "keyword",
      ],
      [/\b\d+(\.\d+){3}(\/\d+)?\b/, "number"],
      [/\b[0-9a-fA-F:]+::[0-9a-fA-F:]*(\/\d+)?\b/, "number"],
      [/\b\d+\b/, "number"],
    ],
  },
});
