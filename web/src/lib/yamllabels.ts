// Labels of the YAML rows of a settings group (components/config/SettingsView).

/** The dotted segments of a YAML setting key, without the "yaml:" prefix and
 * a "#n" suffix: "yaml:amf.ngap.server[1].port" -> amf, ngap, server[1], port. */
export function yamlSegments(key: string): string[] {
  return key.slice(key.indexOf(":") + 1).replace(/#\d+$/, "").split(".");
}

/** Labels keys by their path below what they all share, keeping at least
 * the last segment: ["yaml:logger.file.path", "yaml:logger.level"] ->
 * ["file.path", "level"]; two NGAP servers -> server[0].address,
 * server[1].address. So no two rows of a group read the same. */
export function yamlRowLabels(keys: string[]): string[] {
  const segs = keys.map(yamlSegments);
  if (!segs.length) return [];
  let common = Math.min(...segs.map((x) => x.length - 1));
  for (let i = 0; i < common; i++) {
    if (segs.some((x) => x[i] !== segs[0][i])) {
      common = i;
      break;
    }
  }
  return segs.map((x) => x.slice(common).join("."));
}
