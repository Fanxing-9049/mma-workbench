package main

import "testing"

func TestCatalogShouldStartupScan(t *testing.T) {
	t.Setenv("MMA_CATALOG_SKIP_SCAN", "0")
	t.Setenv("MMA_CATALOG_SCAN_ON_START", "0")
	if !catalogShouldStartupScan(false) {
		t.Fatal("first bootstrap should scan")
	}
	if catalogShouldStartupScan(true) {
		t.Fatal("restart after bootstrap should skip scan")
	}
	t.Setenv("MMA_CATALOG_SCAN_ON_START", "1")
	if !catalogShouldStartupScan(true) {
		t.Fatal("MMA_CATALOG_SCAN_ON_START=1 should force scan")
	}
	t.Setenv("MMA_CATALOG_SKIP_SCAN", "1")
	if catalogShouldStartupScan(false) {
		t.Fatal("MMA_CATALOG_SKIP_SCAN=1 should skip scan")
	}
}
