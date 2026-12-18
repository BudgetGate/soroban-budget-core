package main

import (
	"fmt"
	"strings"
	"time"
)

// notRecorded is shown in the report header when a snapshot field is missing or predates metadata.
const notRecorded = "not recorded"

// reportTimeLayout is the fixed UTC format used for measured times in the report header.
const reportTimeLayout = "2006-01-02T15:04:05Z"

// timeGapWarning is how far apart two snapshots can be measured before the header says so.
const timeGapWarning = 7 * 24 * time.Hour

// snapshotReportTime returns the measured time in reportTimeLayout, or notRecorded.
func snapshotReportTime(s *Snapshot) string {
	if s == nil || s.GeneratedAt == "" {
		return notRecorded
	}
	t, err := time.Parse(time.RFC3339, s.GeneratedAt)
	if err != nil {
		return escapeCell(s.GeneratedAt)
	}
	return t.UTC().Format(reportTimeLayout)
}

// snapshotReportCommit returns the short commit, or notRecorded. "dynamic" is the placeholder
// older snapshots used when they had no commit.
func snapshotReportCommit(s *Snapshot) string {
	if s == nil || s.CommitSHA == "" || s.CommitSHA == "dynamic" {
		return notRecorded
	}
	return escapeCell(shortCommit(s.CommitSHA))
}

// snapshotReportNetwork returns the network, or notRecorded. A snapshot without generated_at
// predates real metadata, so its network (often the placeholder "testnet") is not trusted.
func snapshotReportNetwork(s *Snapshot) string {
	if s == nil || s.GeneratedAt == "" || s.Network == "" {
		return notRecorded
	}
	return escapeCell(s.Network)
}

func functionCount(n int) string {
	if n == 1 {
		return "1 function"
	}
	return fmt.Sprintf("%d functions", n)
}

// FormatReportHeader describes what was compared with what: the baseline and new snapshot
// (short commit, network, measured time in UTC and function count), the core version and the
// protocol version. Missing metadata says "not recorded". It warns when the networks differ or
// the snapshots were measured far apart. An empty baseline is described as a first run.
func FormatReportHeader(baseline, newSnapshot *Snapshot, protocolVersion int) string {
	var b strings.Builder
	if baseline == nil || len(baseline.Functions) == 0 {
		b.WriteString("**Baseline:** no functions yet (first run)\n")
	} else {
		fmt.Fprintf(&b, "**Baseline:** commit %s, network %s, measured %s (%s)\n",
			snapshotReportCommit(baseline), snapshotReportNetwork(baseline), snapshotReportTime(baseline), functionCount(len(baseline.Functions)))
	}
	fmt.Fprintf(&b, "**New snapshot:** commit %s, network %s, measured %s (%s)\n",
		snapshotReportCommit(newSnapshot), snapshotReportNetwork(newSnapshot), snapshotReportTime(newSnapshot), functionCount(len(newSnapshot.Functions)))

	protocol := "not read"
	if protocolVersion > 0 {
		protocol = fmt.Sprintf("%d", protocolVersion)
	}
	fmt.Fprintf(&b, "**Core:** %s · protocol %s\n", escapeCell(currentVersion()), protocol)

	baseNet, newNet := snapshotReportNetwork(baseline), snapshotReportNetwork(newSnapshot)
	if baseline != nil && baseNet != notRecorded && newNet != notRecorded && baseNet != newNet {
		fmt.Fprintf(&b, "⚠️ **Network mismatch:** the baseline was measured on %s and the new snapshot on %s.\n", baseNet, newNet)
	}
	baseTime, newTime := parseReportTime(baseline), parseReportTime(newSnapshot)
	if !baseTime.IsZero() && !newTime.IsZero() {
		gap := newTime.Sub(baseTime)
		if gap < 0 {
			gap = -gap
		}
		if gap > timeGapWarning {
			days := int(gap / (24 * time.Hour))
			unit := "days"
			if days == 1 {
				unit = "day"
			}
			fmt.Fprintf(&b, "⚠️ **Time gap:** the two snapshots were measured %d %s apart.\n", days, unit)
		}
	}
	return b.String()
}

// parseReportTime returns the snapshot's measured time, or the zero time when it is missing or
// unreadable.
func parseReportTime(s *Snapshot) time.Time {
	if s == nil || s.GeneratedAt == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s.GeneratedAt)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}
