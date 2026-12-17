// Block rows of the settings form (components/config/SettingsView).
//
// A YAML key the settings catalog documents as a block of settings (a
// mapping such as upf.pfcp.client or mme.time) is shown as a block row when
// the file leaves it empty: its keys get rows of their own, and the block
// itself never gets a value box (typing into one would turn the mapping
// into a single value). The server marks such rows with type "block"; the
// catalog check here covers a row the server didn't mark.

/** The parts of a parsed setting the check reads. */
export interface BlockSetting {
  kind: string;
  type: string;
  value: string;
}

/** isBlockRow: the setting is an empty block, shown without a value box. */
export function isBlockRow(s: BlockSetting, doc?: { type?: string }): boolean {
  if (s.type === "block") return true;
  return s.kind === "yaml" && doc?.type === "section" && s.value.trim() === "";
}

/** blockSummary is the text a block row shows in place of a value. */
export function blockSummary(key: string): string {
  const name = key.slice(key.indexOf(":") + 1).replace(/#\d+$/, "");
  return `Empty block: the keys under ${name} are set in their own rows, or in Advanced mode`;
}
