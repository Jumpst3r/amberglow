package db

// RequestJobPause sets the pause_requested flag for a job.
func RequestJobPause(jobID string) error {
	_, err := DB.Exec(`UPDATE jobs SET pause_requested = TRUE, updated_at = NOW() WHERE id = $1`, jobID)
	return err
}

// ClearJobPause clears the pause_requested flag for a job.
func ClearJobPause(jobID string) error {
	_, err := DB.Exec(`UPDATE jobs SET pause_requested = FALSE, updated_at = NOW() WHERE id = $1`, jobID)
	return err
}

// IsJobPauseRequested checks whether pause has been requested for a job.
func IsJobPauseRequested(jobID string) (bool, error) {
	var requested bool
	err := DB.QueryRow(`SELECT pause_requested FROM jobs WHERE id = $1`, jobID).Scan(&requested)
	return requested, err
}
