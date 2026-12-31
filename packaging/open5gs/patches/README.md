# Hotfix patches

`install-open5gs.sh` applies every `*.patch` here, in name order, to the
pinned source (`../source.env`) before it builds. Each patch goes through
`git apply --check` first. If a patch no longer applies but its reverse does,
the source already carries the fix: the build skips that patch and logs it.
Anything else fails the build. The patches are part of the build's inputs, so
adding, changing or removing one causes one rebuild.

The folder is empty: the source carries all the fixes EasyOpen5GS needs.
Those include the four EasyIMS VoWiFi fixes, which are commits on EasyCore-gOpen5GS
`main`. The build checks for them through the profile's `REQUIRED_STRINGS`.

Use this folder only for a fix that cannot wait for a commit on the source
repository. Name each patch `NNNN-short-description.patch`, make it with
`git format-patch` against the pinned commit, and drop it once the source
carries the fix (then bump the pin).
