// The SUCI keys page's words and rules (routes/suci.tsx): what each key
// status, profile and SIM field means, which actions a key allows, and the
// text forms (pySim JSON, pySim-shell steps, UERANSIM ue.yaml) a SIM or
// test UE is programmed with. Mirrors internal/provision/suci.go and
// internal/suci. Tested by suci.test.ts.

export type Tone = 'ok' | 'warn' | 'err' | 'info' | 'accent' | 'neutral'

export type KeyStatus = 'active' | 'new' | 'retiring' | 'retired' | 'reinstating' | 'deleting'

/** What each key status means, for its badge and tip. */
export const STATUS: Record<KeyStatus, { label: string; tone: Tone; help: string }> = {
  active: {
    label: 'active',
    tone: 'ok',
    help: 'The deployed UDM loads this key: SIMs that conceal with it register on 5G.',
  },
  new: {
    label: 'new, not deployed',
    tone: 'info',
    help: 'In the draft only. The UDM loads it after the next deployment; program SIMs with it once it is deployed.',
  },
  retiring: {
    label: 'retiring',
    tone: 'warn',
    help: 'Retired in the draft. After the next deployment the UDM stops loading it and SIMs that still use it can no longer register on 5G.',
  },
  retired: {
    label: 'retired',
    tone: 'neutral',
    help: 'Kept in the secret store but not loaded by the UDM. Reinstate it to load it again, or delete it for good.',
  },
  reinstating: {
    label: 'reinstating',
    tone: 'info',
    help: 'Reinstated in the draft: the UDM loads it again after the next deployment.',
  },
  deleting: {
    label: 'deleting',
    tone: 'err',
    help: 'Deleted in the draft: the next deployment removes its file and its stored private key. There is no way back.',
  },
}

/** The two ECIES profiles of TS 33.501 Annex C. */
export const PROFILES: Record<number, { letter: 'A' | 'B'; curve: string; name: string; help: string }> = {
  1: {
    letter: 'A',
    curve: 'X25519',
    name: 'Profile A (X25519)',
    help: 'ECIES profile A: Curve25519 key agreement (X25519), AES-128 in CTR mode and HMAC-SHA-256. The public key is 32 bytes. Protection scheme identifier 1.',
  },
  2: {
    letter: 'B',
    curve: 'secp256r1',
    name: 'Profile B (secp256r1)',
    help: 'ECIES profile B: NIST P-256 (secp256r1) key agreement, AES-128 in CTR mode and HMAC-SHA-256. The public key is the compressed 33-byte point. Protection scheme identifier 2.',
  },
}

export function profileOf(scheme: number) {
  return PROFILES[scheme] ?? { letter: '?', curve: '?', name: `scheme ${scheme}`, help: '' }
}

export interface KeyLike {
  id: number
  scheme: number
  retired: boolean
  status: string
  stored: boolean
  published?: string
}

/** What a key allows on this page (the server checks the same rules). */
export function keyActions(k: KeyLike, keys: KeyLike[], has5G: boolean) {
  const loaded = keys.filter((x) => !x.retired && x.status !== 'deleting')
  const last = has5G && !k.retired && loaded.length <= 1
  return {
    retire: !k.retired && k.status !== 'deleting' && !last,
    retireWhyNot: last ? 'This is the last key the UDM loads: generate its replacement first.' : '',
    reinstate: k.retired && k.status !== 'deleting' && k.stored && !k.published,
    // Deleting needs the retirement deployed (or a key never deployed).
    delete: k.retired && k.status === 'retired',
    deleteWhyNot:
      k.status === 'retiring' ? 'Deploy the retirement first: the UDM still loads this key.' : !k.retired ? 'Retire the key first.' : '',
    label: k.status !== 'deleting',
  }
}

/** pySimJSON is EF.SUCI_Calc_Info as pySim-shell's update_binary_decoded takes it. */
export function pySimJSON(ci: unknown, pretty = false): string {
  return pretty ? JSON.stringify(ci, null, 2) : JSON.stringify(ci)
}

/** The ue.yaml lines of a UERANSIM test UE for one key. */
export function ueransimYaml(u: { protectionScheme: number; homeNetworkPublicKey: string; homeNetworkPublicKeyId: number; routingIndicator: string }): string {
  return [
    `protectionScheme: ${u.protectionScheme}`,
    `homeNetworkPublicKey: '${u.homeNetworkPublicKey}'`,
    `homeNetworkPublicKeyId: ${u.homeNetworkPublicKeyId}`,
    `routingIndicator: '${u.routingIndicator}'`,
  ].join('\n')
}

/**
 * routingIndicatorHex is EF.Routing_Indicator's content (TS 31.102
 * §4.4.11.11): the 1-4 digits in swapped-nibble BCD padded with F, then two
 * RFU bytes (FF).
 */
export function routingIndicatorHex(ri: string): string {
  const d = (ri + 'ffff').slice(0, 4)
  return (d[1] + d[0] + d[3] + d[2] + 'ffff').toLowerCase()
}

/**
 * pySimSteps is a worked pySim-shell session for a USIM where the phone
 * computes the SUCI (the most widely supported set-up): each command with
 * what it does. ADM1 stays a placeholder; nothing here is secret.
 */
export function pySimSteps(ci: unknown, routingIndicator: string): { cmd: string; why: string }[] {
  return [
    { cmd: 'verify_adm <ADM1>', why: 'Unlocks writing with the card\u2019s ADM1 key (from the SIM vendor\u2019s card data).' },
    { cmd: 'select ADF.USIM/EF.UST', why: 'Opens the USIM Service Table, the list of features the SIM offers.' },
    {
      cmd: 'ust_service_activate 124',
      why: 'Service n\u00b0124, subscription identifier privacy: the SIM carries the SUCI files below. Without it the phone sends the null scheme (identity in clear).',
    },
    {
      cmd: 'ust_service_deactivate 125',
      why: 'Service n\u00b0125 off: the phone (not the SIM) computes the SUCI from the files below. Cards that compute it themselves turn 125 on and take the same data in their own file (DF.SAIP/EF.SUCI_Calc_Info_USIM on SAIP cards).',
    },
    { cmd: 'select ADF.USIM/DF.5GS/EF.SUCI_Calc_Info', why: 'Opens the file with the protection schemes and the home-network public keys.' },
    { cmd: `update_binary_decoded '${pySimJSON(ci)}'`, why: 'Writes it: pySim encodes the JSON into the file\u2019s TLV format (update_binary with the hex form does the same).' },
    { cmd: 'select ADF.USIM/DF.5GS/EF.Routing_Indicator', why: 'Opens the routing indicator file.' },
    {
      cmd: `update_binary ${routingIndicatorHex(routingIndicator)}`,
      why: `Writes routing indicator ${routingIndicator} (BCD, padded with F, then two spare bytes). Open5GS doesn\u2019t route on it; 0000 means none.`,
    },
  ]
}

/** Upper- or lower-case hex. */
export function hexCase(h: string, upper: boolean): string {
  return upper ? h.toUpperCase() : h.toLowerCase()
}

/** The badge words for "what the UDM loads now". */
export function liveSummary(live: { keys: { published?: string; loads: boolean; planned: boolean }[]; published_in_use: boolean }): {
  tone: Tone
  text: string
} {
  if (live.keys.length === 0) return { tone: 'neutral', text: 'no keys loaded' }
  if (live.published_in_use) return { tone: 'err', text: 'loads public sample keys' }
  if (live.keys.some((k) => !k.loads)) return { tone: 'warn', text: 'a key file is missing or invalid' }
  if (live.keys.some((k) => !k.planned)) return { tone: 'warn', text: 'differs from the plan' }
  return { tone: 'ok', text: `${live.keys.length} key${live.keys.length === 1 ? '' : 's'} loaded` }
}
