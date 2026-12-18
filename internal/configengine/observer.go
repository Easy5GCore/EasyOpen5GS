package configengine

import "context"

// FileNote is a finding about a file of a review that isn't a syntax or
// native-validator matter: for example the core plan's rules applied to the
// performance block of sgwu.yaml.
type FileNote struct {
	Path     string `json:"path" example:"/etc/open5gs/sgwu.yaml"`
	Field    string `json:"field,omitempty" required:"false" example:"sgwu.cpu_affinity" doc:"The core plan field the finding is about"`
	Severity string `json:"severity" enum:"error,warning,info"`
	Message  string `json:"message"`
	// FixLabel and FixContent offer a one-click correction: put FixContent
	// into the draft of Path (PUT .../draft/file).
	FixLabel   string `json:"fix_label,omitempty" required:"false" doc:"What the offered correction does"`
	FixContent string `json:"fix_content,omitempty" required:"false" doc:"The file content with the correction applied"`
}

// FileObserver lets another part of the application (the core plan) look at
// files of a component: it rules on a file in a review, and follows it once
// it changed.
type FileObserver interface {
	// FileNotes returns findings for the content a review is about to apply.
	FileNotes(ctx context.Context, component, path, content string) []FileNote
	// FileChanged is called after a file of the component changed outside a
	// core deployment: a file-page apply or rollback, or an edit made outside
	// EasyOpen5GS. content is the new content.
	FileChanged(ctx context.Context, component, path, content string)
}

// SetObserver sets the file observer.
func (e *Engine) SetObserver(o FileObserver) { e.observer = o }
