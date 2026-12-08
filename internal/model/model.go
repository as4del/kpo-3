package model

import "time"

const MaxFileSize int64 = 10 << 20

type Artifact struct {
	ID        string    `json:"id"`
	Filename  string    `json:"filename"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

type Submission struct {
	ID           string    `json:"id"`
	Student      string    `json:"student"`
	AssignmentID string    `json:"assignment_id"`
	ArtifactID   string    `json:"artifact_id"`
	CreatedAt    time.Time `json:"created_at"`
}

type Check struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Details string `json:"details"`
}

type Report struct {
	ID         string     `json:"id"`
	Submission Submission `json:"submission"`
	Status     string     `json:"status"`
	Success    bool       `json:"success"`
	Checks     []Check    `json:"checks"`
	CreatedAt  time.Time  `json:"created_at"`
}

type Result struct {
	Submission Submission `json:"submission"`
	Report     *Report    `json:"report,omitempty"`
	Error      *APIError  `json:"error,omitempty"`
}

type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type AssignmentReports struct {
	AssignmentID string   `json:"assignment_id"`
	Total        int      `json:"total"`
	Passed       int      `json:"passed"`
	Failed       int      `json:"failed"`
	Pending      int      `json:"pending"`
	Submissions  []Result `json:"submissions"`
}
