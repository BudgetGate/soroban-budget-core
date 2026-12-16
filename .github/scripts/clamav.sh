#!/bin/sh
# Scans /scan with ClamAV. Runs inside the clamav/clamav container, started by the Malware scan
# workflow. Exits 1 when malware is found and 2 when the scan itself did not work.
set -u

# The image has signatures from the day it was built; get today's.
freshclam --stdout || echo "::warning::Could not update the virus signatures; using the ones in the image."

# A scanner that finds nothing looks the same as a broken one, so first prove that it detects the
# harmless EICAR test file. It is put together here so that this script is not detected itself.
mkdir /tmp/selftest
# shellcheck disable=SC2016
printf '%s%s' 'X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-' 'ANTIVIRUS-TEST-FILE!$H+H*' > /tmp/selftest/eicar.txt
clamscan --no-summary /tmp/selftest
if [ $? -ne 1 ]; then
  echo "::error::ClamAV did not detect the test file, so this scan cannot be trusted."
  exit 2
fi

# Files that were looked at and are known to be harmless, each listed by its SHA-256 and size.
allowed=/scan/repo/.github/clamav-allowed.sfp
[ -f "$allowed" ] && cp "$allowed" /var/lib/clamav/

# Go's download cache holds the same files as the unpacked modules next to it.
clamscan --recursive --infected --exclude-dir='^/scan/repo/\.git$' --exclude-dir='^/scan/modules/cache$' /scan
status=$?
[ "$status" -eq 1 ] && echo "::error::ClamAV found malware; see the FOUND lines above. Do not check out this branch on your computer."
exit "$status"
