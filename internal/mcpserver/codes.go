package mcpserver

import (
	"errors"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/active-lens/core/store"
)

// The codes of this server's tool errors, beside mcptool's own
// invalid_arguments and internal_error. No tool has a required argument, so
// missing_argument never comes. usage.md's recovery table lists every one;
// usage_test.go pins that.
const (
	CodeNoData          = "no_data"          // nothing has been recorded yet
	CodeStoreUnreadable = "store_unreadable" // the record cannot be opened or read, or kept changing
	CodeConfigInvalid   = "config_invalid"   // config.toml cannot be read or used
	CodeRangeTooLarge   = "range_too_large"  // the period is over the tool's limit of days
)

var errNoData = mcptool.NewError(CodeNoData, "nothing has been recorded on this machine yet. "+startRecording)

const startRecording = "The user starts recording in the ActiveLens app, or runs `active-lens install`."

// storeError turns what store.View reports into a tool error.
func storeError(err error) error {
	switch {
	case errors.Is(err, store.ErrNoStore):
		return errNoData
	case errors.Is(err, store.ErrUnreadable):
		return mcptool.Errorf(CodeStoreUnreadable, "%v", err).AsRetryable()
	default:
		return err
	}
}

// invalid is a refused value of the named argument.
func invalid(argument, format string, args ...any) error {
	return mcptool.Errorf(mcptool.CodeInvalidArguments, format, args...).With("argument", argument)
}
