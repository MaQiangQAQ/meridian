export interface ParsedModelName {
  cleanName: string;
  nodeTag: string | null;
  badgeClass: string;
}

const NODE_TAG_RE = /(?:\s*[·•-]\s*)?\[([a-zA-Z0-9+_-]+)\]\s*$/;

export function nodeTagBadgeClass(tag: string): string {
  const lower = tag.toLowerCase();
  // Pool C (gpu-worker multi-GPU node): NVIDIA Emerald Green
  if (lower.includes("gpu-worker")) {
    return "border-emerald-500/45 bg-emerald-500/15 text-emerald-700 dark:text-emerald-300";
  }
  // Pool B (gamma): Violet
  if (lower.includes("gamma") || lower.includes("delta")) {
    return "border-violet-500/45 bg-violet-500/15 text-violet-700 dark:text-violet-300";
  }
  // Pool C (epsilon): Teal
  if (lower.includes("epsilon")) {
    return "border-teal-500/45 bg-teal-500/15 text-teal-700 dark:text-teal-300";
  }
  // Pool A Multi-Node (alpha+beta): Rose (distinct heavyweight dual-node accent)
  if (lower.includes("+")) {
    return "border-rose-500/45 bg-rose-500/15 text-rose-700 dark:text-rose-300";
  }
  // Pool A Worker (beta): Amber (clear warm contrast against alpha blue)
  if (lower.includes("beta")) {
    return "border-amber-500/45 bg-amber-500/15 text-amber-700 dark:text-amber-300";
  }
  // Pool A Head (alpha): Blue
  return "border-blue-500/45 bg-blue-500/15 text-blue-700 dark:text-blue-300";
}

export function splitModelNodeTag(displayName: string): ParsedModelName {
  const match = NODE_TAG_RE.exec(displayName);
  if (!match) {
    return { cleanName: displayName, nodeTag: null, badgeClass: "" };
  }
  const nodeTag = match[1];
  const cleanName = displayName.slice(0, match.index).trim();
  return {
    cleanName: cleanName || displayName,
    nodeTag,
    badgeClass: nodeTagBadgeClass(nodeTag),
  };
}
