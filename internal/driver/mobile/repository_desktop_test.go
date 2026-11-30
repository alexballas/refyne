//go:build !ios && !android

package mobile

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/alexballas/refyne/v2/storage"
	"github.com/alexballas/refyne/v2/storage/repository"
)

func TestFileRepositoryReaderSeeker(t *testing.T) {
	// on desktop builds the mobile driver uses the internal FileRepository instead
	r, err := (&mobileFileRepo{}).ReaderSeeker(storage.NewFileURI("/foo"))
	assert.ErrorIs(t, err, repository.ErrOperationNotSupported)
	assert.True(t, r == nil, "expected a nil interface, got %#v", r)
}
