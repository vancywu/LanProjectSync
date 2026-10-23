package main

import "lanprojectsync/internal/hostinfo"

func snapshotMetrics() (any, error) { return hostinfo.Snapshot() }
