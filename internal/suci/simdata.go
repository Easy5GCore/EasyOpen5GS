package suci

import (
	"encoding/hex"
	"fmt"
)

// SIM-side data (TS 31.102 §4.4.11): what a SIM vendor or pySim needs to
// make a USIM conceal its SUPI with these keys.
//
// EF.SUCI_Calc_Info (TS 31.102 §4.4.11.8) holds the protection schemes in
// priority order, each with a key index (1-based, into the public key
// list; 0 for the null scheme), then the list of home-network public keys
// with their identifiers. The JSON shape is pySim's (pySim/ts_31_102.py,
// EF_SUCI_Calc_Info), which pySim-shell's `update_binary_decoded` takes.

// ProtScheme is one entry of the protection scheme list.
type ProtScheme struct {
	Priority   int `json:"priority" doc:"0 is tried first"`
	Identifier int `json:"identifier" doc:"Protection scheme: 0 null, 1 profile A, 2 profile B"`
	KeyIndex   int `json:"key_index" doc:"1-based index into hnet_pubkey_list; 0 for the null scheme"`
}

// HnetPubkey is one home-network public key.
type HnetPubkey struct {
	Identifier int    `json:"hnet_pubkey_identifier" doc:"The key ID (home network public key identifier), 1-254"`
	Pubkey     string `json:"hnet_pubkey" doc:"The public key in hex: 32 bytes (profile A) or the compressed 33-byte point (profile B)"`
}

// CalcInfo is EF.SUCI_Calc_Info in pySim's JSON form.
type CalcInfo struct {
	ProtSchemeIDList []ProtScheme `json:"prot_scheme_id_list"`
	HnetPubkeyList   []HnetPubkey `json:"hnet_pubkey_list"`
}

// KeyRef is a public key with its identifier.
type KeyRef struct {
	ID  int
	Key PublicKey
}

// NewCalcInfo lists keys in the order given (highest priority first),
// then the null scheme as the last resort (pySim's and sysmocom's
// examples do the same; a UE that supports none of the listed schemes
// uses the null scheme anyway, TS 33.501 §6.12.2).
func NewCalcInfo(keys []KeyRef) CalcInfo {
	ci := CalcInfo{ProtSchemeIDList: []ProtScheme{}, HnetPubkeyList: []HnetPubkey{}}
	for i, k := range keys {
		ci.ProtSchemeIDList = append(ci.ProtSchemeIDList, ProtScheme{Priority: i, Identifier: int(k.Key.Scheme()), KeyIndex: i + 1})
		ci.HnetPubkeyList = append(ci.HnetPubkeyList, HnetPubkey{Identifier: k.ID, Pubkey: k.Key.Hex()})
	}
	ci.ProtSchemeIDList = append(ci.ProtSchemeIDList, ProtScheme{Priority: len(keys), Identifier: int(Null), KeyIndex: 0})
	return ci
}

// Hex is the file's content as BER-TLV, lower-case hex (what a SIM
// vendor's personalisation file or `update_binary` takes; the card pads
// the rest of the file with FF): A0 (scheme id, key index)… A1 (80 key id,
// 81 public key)….
func (ci CalcInfo) Hex() (string, error) {
	var a0 []byte
	for _, p := range ci.ProtSchemeIDList {
		a0 = append(a0, byte(p.Identifier), byte(p.KeyIndex))
	}
	var a1 []byte
	for _, k := range ci.HnetPubkeyList {
		pk, err := hex.DecodeString(k.Pubkey)
		if err != nil {
			return "", fmt.Errorf("key %d: %w", k.Identifier, err)
		}
		a1 = append(a1, tlv(0x80, []byte{byte(k.Identifier)})...)
		a1 = append(a1, tlv(0x81, pk)...)
	}
	out := tlv(0xa0, a0)
	out = append(out, tlv(0xa1, a1)...)
	return hex.EncodeToString(out), nil
}

// tlv encodes one BER-TLV (definite length, short or long form).
func tlv(tag byte, v []byte) []byte {
	out := []byte{tag}
	switch n := len(v); {
	case n < 0x80:
		out = append(out, byte(n))
	case n < 0x100:
		out = append(out, 0x81, byte(n))
	default:
		out = append(out, 0x82, byte(n>>8), byte(n))
	}
	return append(out, v...)
}

// UERANSIM is the part of a UERANSIM ue.yaml that conceals the SUPI with
// a key.
type UERANSIM struct {
	ProtectionScheme       int    `json:"protectionScheme" doc:"1 profile A, 2 profile B"`
	HomeNetworkPublicKey   string `json:"homeNetworkPublicKey" doc:"The public key in hex (profile B: compressed, 66 digits)"`
	HomeNetworkPublicKeyID int    `json:"homeNetworkPublicKeyId" doc:"The key ID"`
	RoutingIndicator       string `json:"routingIndicator" doc:"Routing indicator, 1-4 digits"`
}

// DefaultRoutingIndicator is the routing indicator EasyOpen5GS hands out:
// TS 23.003 §2.2B's "0000" (no routing); Open5GS doesn't route on it.
const DefaultRoutingIndicator = "0000"

// NewUERANSIM is the ue.yaml fields for key id.
func NewUERANSIM(id int, k PublicKey) UERANSIM {
	return UERANSIM{ProtectionScheme: int(k.Scheme()), HomeNetworkPublicKey: k.Hex(), HomeNetworkPublicKeyID: id,
		RoutingIndicator: DefaultRoutingIndicator}
}
