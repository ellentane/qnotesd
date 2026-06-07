package store

import "time"

type RawEvent struct {
	ID                  string
	CreatedAt           time.Time
	CaptureWindowID     string
	Source              string
	SourcePath          string
	ContentHash         string
	Content             string
	RedactedContent     string
	IngestStatus        string
	IngestError         string
	WidgetClearedAt     *time.Time
	ClassificationJobID string
}

type ClassificationJob struct {
	ID            string
	RawEventID    string
	Status        string
	AttemptCount  int
	NextAttemptAt time.Time
	StartedAt     *time.Time
	FinishedAt    *time.Time
	LastError     string
	ModelUsed     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type ClassificationQuarantine struct {
	ID          string
	JobID       string
	RawEventID  string
	Reason      string
	DetailsJSON string
	CreatedAt   time.Time
}

type Item struct {
	ID                     string
	Revision               int
	Project                string
	Kind                   string
	Title                  string
	Body                   string
	Status                 string
	Priority               string
	DueAt                  *time.Time
	Confidence             float64
	SourceRawEventID       string
	TagsJSON               string
	AcceptanceCriteriaJSON string
	MetadataJSON           string
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

type ItemTransition struct {
	ItemID       string
	FromRevision int
	NewStatus    string
	EventType    string
	PayloadJSON  string
	Now          time.Time
}

type EvidenceObservation struct {
	ID           string
	ItemID       string
	ItemRevision int
	SessionID    string
	Kind         string
	Subject      string
	Result       string
	PayloadJSON  string
	CreatedAt    time.Time
}

type CompletionAttempt struct {
	ID               string
	IdempotencyKey   string
	RequestHash      string
	ItemID           string
	ExpectedRevision int
	Disposition      string
	Accepted         bool
	ResultJSON       string
	CreatedAt        time.Time
}

type TodoEntry struct {
	TodoID      string
	SourcePath  string
	RawEventID  string
	ItemID      string
	ContentHash string
	LastDone    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	DeletedAt   *time.Time
}

type TodoEntryLink struct {
	TodoID    string
	ItemID    string
	LastDone  bool
	DeletedAt *time.Time
}

type AuditEvent struct {
	ID          string
	EventType   string
	EntityType  string
	EntityID    string
	Severity    string
	PayloadJSON string
	CreatedAt   time.Time
}

type ContextQuery struct {
	Project  string
	Statuses []string
	Limit    int
}

type Counts struct {
	RawEvents         int
	QueuedJobs        int
	RunningJobs       int
	FailedJobs        int
	QuarantinedJobs   int
	ActiveTodoEntries int
}
