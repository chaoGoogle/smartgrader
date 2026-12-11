package model

import "time"

// CapabilityTier constants matching PRD v2.2 & frontend client.
const (
	TierL1Text           = "L1_TEXT"
	TierL1DiagramCalc    = "L1_DIAGRAM_CALC"
	TierL2BinaryVertical = "L2_BINARY_VERTICAL"
	TierL3CircuitDrawing = "L3_CIRCUIT_DRAWING"
)

// ValidCapabilityTier reports whether s is a supported capability tier.
func ValidCapabilityTier(s string) bool {
	switch s {
	case TierL1Text, TierL1DiagramCalc, TierL2BinaryVertical, TierL3CircuitDrawing:
		return true
	default:
		return false
	}
}

// ReviewStatus constants enforcing mandatory human review before official publication.
const (
	StatusPendingOCR       = "pending_ocr"
	StatusOCRFailed        = "ocr_failed"
	StatusAIDraft          = "ai_draft"
	StatusTeacherConfirmed = "teacher_confirmed"
)

// ValidReviewStatus reports whether s is a valid submission review status.
func ValidReviewStatus(s string) bool {
	switch s {
	case StatusPendingOCR, StatusOCRFailed, StatusAIDraft, StatusTeacherConfirmed:
		return true
	default:
		return false
	}
}

// TeacherUser represents a teacher account row and API profile.
type TeacherUser struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	DisplayName  string    `json:"display_name"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	IsActive     bool      `json:"is_active"`
	CreatedAt    time.Time `json:"created_at"`
}

// ImageAsset represents a deduplicated image asset with multi-tier derived files.
type ImageAsset struct {
	ID                int64     `json:"id"`
	SHA256            string    `json:"sha256"`
	OriginalFilename  string    `json:"original_filename"`
	OriginalSizeBytes int64     `json:"original_size_bytes"`
	ArchiveSizeBytes  int64     `json:"archive_size_bytes"`
	Width             int       `json:"width"`
	Height            int       `json:"height"`
	ArchivePath       string    `json:"archive_path"`
	OCRPath           string    `json:"ocr_path"`
	PreviewPath       string    `json:"preview_path"`
	ThumbPath         string    `json:"thumb_path"`
	AllowedOwnerIDs   []int64   `json:"allowed_owner_ids_json"`
	CreatedAt         time.Time `json:"created_at"`
}

// RosterEntry represents one student in an assignment roster.
type RosterEntry struct {
	StudentNo   string `json:"student_no"`
	StudentName string `json:"student_name"`
	Grade       string `json:"grade,omitempty"`
	ClassName   string `json:"class_name,omitempty"`
	Note        string `json:"note,omitempty"`
}

// ChecklistItem represents a rubric checklist item (used both for drafts and L3 review states).
type ChecklistItem struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	Desc        string  `json:"desc"`
	Points      float64 `json:"points"`
	Mode        string  `json:"mode"`
	Checked     *bool   `json:"checked,omitempty"`
	AISuggested *bool   `json:"ai_suggested,omitempty"`
	Reason      string  `json:"reason,omitempty"`
}

// Assignment represents a homework grading task owned by a teacher.
type Assignment struct {
	ID         int64         `json:"id"`
	OwnerID    *int64        `json:"owner_id,omitempty"`
	Title      string        `json:"title"`
	CourseName string        `json:"course_name"`
	TotalScore float64       `json:"total_score"`
	Roster     []RosterEntry `json:"roster_json"`
	CreatedAt  time.Time     `json:"created_at"`
}

// AssignmentQuestion represents a single question rubric inside an assignment.
type AssignmentQuestion struct {
	ID                    int64          `json:"id"`
	AssignmentID          int64          `json:"assignment_id"`
	OrderIndex            int            `json:"order_index"`
	QuestionNo            string         `json:"question_no"`
	Title                 string         `json:"title"`
	CapabilityTier        string         `json:"capability_tier"`
	MaxScore              float64        `json:"max_score"`
	ReferenceImageID      *int64         `json:"reference_image_id"`
	ReferenceImageURL     *string        `json:"reference_image_url,omitempty"`
	DiagramAsScoringPoint bool           `json:"diagram_as_scoring_point"`
	VerifierPlugin        *string        `json:"verifier_plugin"`
	VerifierParams        map[string]any `json:"verifier_params_json"`
	ChecklistItems        []ChecklistItem `json:"checklist_items_json"`
	RubricFlags           map[string]any `json:"rubric_flags_json,omitempty"`
	CustomPrompt          string         `json:"custom_prompt"`
	StandardAnswer        string         `json:"standard_answer"`
}

// Submission represents one student's homework submission and review gate state.
type Submission struct {
	ID             int64      `json:"id"`
	AssignmentID   int64      `json:"assignment_id"`
	StudentNo      string     `json:"student_no"`
	StudentName    string     `json:"student_name"`
	PageImageIDs   []int64    `json:"page_image_ids_json"`
	ReviewStatus   string     `json:"review_status"`
	PriorityScore  float64    `json:"priority_score"`
	PriorityTags   []string   `json:"priority_tags_json"`
	AIDraftTotal   float64    `json:"ai_draft_total"`
	FinalTotal     *float64   `json:"final_total"`
	TeacherComment string     `json:"teacher_comment"`
	ConfirmedAt    *time.Time `json:"confirmed_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// SubmissionQuestionGrade represents a per-question grading & teacher review record.
type SubmissionQuestionGrade struct {
	ID                 int64           `json:"id"`
	SubmissionID       int64           `json:"submission_id,omitempty"`
	QuestionID         int64           `json:"question_id"`
	QuestionNo         string          `json:"question_no,omitempty"`
	QuestionTitle      string          `json:"question_title,omitempty"`
	CapabilityTier     string          `json:"capability_tier,omitempty"`
	MaxScore           float64         `json:"max_score,omitempty"`
	ReferenceImageURL  *string         `json:"reference_image_url"`
	ExtractedContent   map[string]any  `json:"extracted_content_json"`
	VerifierDiff       map[string]any  `json:"verifier_diff_json"`
	ChecklistState     []ChecklistItem `json:"checklist_state_json"`
	CroppedDiagramPath *string         `json:"cropped_diagram_path,omitempty"`
	CroppedDiagramURL  *string         `json:"cropped_diagram_url"`
	AIDraftScore       float64         `json:"ai_draft_score"`
	FinalScore         *float64        `json:"final_score"`
	NeedsAttention     bool            `json:"needs_attention"`
	AttentionReason    string          `json:"attention_reason"`
	Feedback           string          `json:"feedback"`
	TeacherAdjusted    bool            `json:"teacher_adjusted"`
	QuestionPageIndex  *int            `json:"question_page_index,omitempty"`
}

// VerifierPluginMeta describes a registered deterministic verifier plugin.
type VerifierPluginMeta struct {
	PluginID string `json:"plugin_id"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
}

// RuntimeSettings matches the frontend RuntimeSettings payload on /api/settings.
type RuntimeSettings struct {
	OcrPrompt                  string               `json:"ocr_prompt"`
	AnalyzeRubricPrompt        string               `json:"analyze_rubric_prompt"`
	LLMAPIBaseURL              string               `json:"llm_api_base_url"`
	LLMAPIKey                  string               `json:"llm_api_key"`
	LLMModelName               string               `json:"llm_model_name"`
	LLMTimeoutSeconds          float64              `json:"llm_timeout_seconds"`
	LLMMaxTokens               int                  `json:"llm_max_tokens"`
	ImageLosslessSlimEnabled   bool                 `json:"image_lossless_slim_enabled"`
	MandatoryHumanReviewLocked bool                 `json:"mandatory_human_review_locked"`
	VerifierPlugins            []VerifierPluginMeta `json:"verifier_plugins"`
}
