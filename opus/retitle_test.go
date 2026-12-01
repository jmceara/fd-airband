package opus

import (
	"bytes"
	"testing"
)

// The chained stream carries the title in its OpusTags.
func TestOggWriterWritesUserComments(t *testing.T) {
	var b bytes.Buffer
	if _, err := NewOggWriter(&b, 1, 8000, 1, 10, "v", "TITLE=Tower"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b.Bytes(), []byte("TITLE=Tower")) {
		t.Error("OpusTags lacks the comment")
	}
}
