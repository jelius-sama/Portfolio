package subsys_types

// WorkReq is the struct we populate from the multipart form.
type WorkReq struct {
    Name         string
    Email        string
    Phone        string
    Service      string
    Title        string
    Description  string
    TechPref     string
    TimelineDays string
    DailyRate    string
    Notes        string
    Attachments  []AttachmentMeta
}

// AttachmentMeta holds file metadata only — we do not buffer the full
// file contents in the struct; callers that need the bytes should read
// from the multipart.File directly before this handler returns.
type AttachmentMeta struct {
    Filename string
    Size     int64
    MIMEType string
    TempPath string
}

// emailData is the template data bag passed to emailHTMLTemplate.
type EmailData struct {
    Name         string
    Email        string
    Phone        string
    Service      string
    Title        string
    Description  string
    TechPref     string
    TimelineDays string
    DailyRate    string
    Notes        string
    Attachments  []AttachmentMeta
    ReceivedAt   string
}

type DenyReason int

const (
    DRNilAndAllow DenyReason = iota
    DRBanned                 // lifetime ban (exceeded max requests)
    DRTooFast                // within the 60-second sliding window
)

