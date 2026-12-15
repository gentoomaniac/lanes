package api

import "testing"

// LimitTrelloDownloads shrinks the download budgets of the Trello import for one test.
func LimitTrelloDownloads(t *testing.T, perImport, perDay int64) {
	t.Helper()
	oldPerImport, oldPerDay := maxDownloadBytesPerImport, maxDownloadBytesPerDay
	maxDownloadBytesPerImport, maxDownloadBytesPerDay = perImport, perDay
	t.Cleanup(func() { maxDownloadBytesPerImport, maxDownloadBytesPerDay = oldPerImport, oldPerDay })
}
