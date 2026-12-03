package main

import "time"

// The report for the developer: a zip of the logs on the desktop. Stubs: the behaviour follows in the next commit.

const devReportTail = 5 << 20

func scrubReport(s string) string { return s }

func buildDevReport(destDir, logDir, info string, now time.Time) (string, error) { return "", nil }

func desktopDir() string { return "" }
