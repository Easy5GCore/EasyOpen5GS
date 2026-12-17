# Sourced by install-open5gs.sh (and by internal/suci's test of it).
#
# The six sample SUCI home network keys every Open5GS source tree and Ubuntu
# package ships (configs/open5gs/hnet: curve25519-1/3/5.key and
# secp256r1-2/4/6.key, installed to /etc/open5gs/hnet), by the SHA-256 of the
# file. Their private halves are public, so EasyOpen5GS refuses them
# (internal/suci) and generates its own keys (eo5gs-hnet-<id>-*.key).
HNET_SAMPLE_SHA256="
98fd1dc35222c13742c8c0045708099a9eab8b21355f2994b0f082517db2cb0b
358016a243db5dc8a9b260324c55748c07ae7c4db61254fbf335c012b3756bbe
5244858eab225d2c9027ec9529681d240b3e8e9f03016e839accfa13186447b0
0bc95ff67de7f61f5cdc8e187a90b8021a15886e15b2ee38b3c533e99f006a06
2c7f8c8b93c266c96614ab2a2f4ac6040c7284cdde448c02247952809a0a7307
6879c1e6bce1348a28b6527c27bce1c5f5bad6fd3e0507c2186b74590c116c07
"

# remove_hnet_samples HNET_DIR CONFIG_DIR removes the files in HNET_DIR whose
# content is one of the sample keys, unless a configuration in CONFIG_DIR
# (*.yaml, e.g. the packages' udm.yaml) names the file. EasyOpen5GS's own
# keys (eo5gs-*) and every other file are left alone; a missing HNET_DIR is
# fine and a second run finds nothing to do.
remove_hnet_samples() {
	local dir=$1 conf=$2 f name sum
	[ -d "$dir" ] || return 0
	for f in "$dir"/*; do
		if [ -L "$f" ] || [ ! -f "$f" ]; then
			continue
		fi
		name=${f##*/}
		case $name in eo5gs-*) continue ;; esac
		sum=$(sha256sum <"$f" 2>/dev/null) || continue
		sum=${sum%% *}
		[ ${#sum} -eq 64 ] || continue
		case $HNET_SAMPLE_SHA256 in *"$sum"*) ;; *) continue ;; esac
		if grep -qsF -- "$name" "$conf"/*.yaml; then
			echo "core build: kept the Open5GS sample SUCI key $f (a configuration in $conf names it)"
			continue
		fi
		rm -f -- "$f" && echo "core build: removed the Open5GS sample SUCI key $f (its private key is public)"
	done
}
