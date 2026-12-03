package ext

// RecordAnalytics turns on recording the data only operator dashboards read:
// each question's retrieval scores, every outbound API call, per-route
// request tallies, and a daily snapshot of table sizes. Off by default, so a
// self-hosted install keeps nothing it has no page to show; a deployment that
// ships such dashboards sets it from an init function. The token ledger,
// account activity and the audit and security logs are kept either way: the
// core reads them.
var RecordAnalytics bool
