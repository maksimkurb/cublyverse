package unibot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Limits of a document. The size is the smallest limit of the supported
// messengers with room to spare; the file is held in memory.
const (
	MaxDocumentBytes        = 20 << 20
	MaxDocumentCaptionRunes = 1024
)

// Document is a file sent to a chat.
type Document struct {
	// FileName is shown to the user and keeps the extension.
	FileName string
	MIMEType string
	Data     []byte
	// Caption is plain text next to the file; it shows up in notifications.
	Caption string
}

// Validate checks the file and the caption.
func (d Document) Validate() error {
	switch {
	case d.FileName == "" || strings.ContainsAny(d.FileName, "/\\\r\n\""):
		return errors.New("document needs a plain file name")
	case d.MIMEType == "" || strings.ContainsAny(d.MIMEType, "\r\n"):
		return errors.New("document needs a MIME type")
	case len(d.Data) == 0:
		return errors.New("document is empty")
	case len(d.Data) > MaxDocumentBytes:
		return fmt.Errorf("document is %d bytes, max %d", len(d.Data), MaxDocumentBytes)
	case utf8.RuneCountInString(d.Caption) > MaxDocumentCaptionRunes:
		return fmt.Errorf("caption is longer than %d characters", MaxDocumentCaptionRunes)
	}
	return nil
}

// DocumentTransport is an optional Transport capability: it sends files.
type DocumentTransport interface {
	SendDocument(ctx context.Context, address Address, document Document) (SentMessage, error)
}

// SendDocument sends a file to one chat.
func (r *Runtime) SendDocument(ctx context.Context, address Address, document Document) (SentMessage, error) {
	if err := document.Validate(); err != nil {
		return SentMessage{}, err
	}
	transport, err := r.transport(address.Platform)
	if err != nil {
		return SentMessage{}, err
	}
	sender, ok := transport.(DocumentTransport)
	if !ok {
		return SentMessage{}, fmt.Errorf("%s does not support documents", address.Platform)
	}
	return sender.SendDocument(ctx, address, document)
}

// SendDocumentToPrincipal sends a file to the bindings of a principal selected
// by the delivery options, with the same rules as SendToPrincipal. It returns
// ErrNoBindings when there is no linked messenger at all.
func (r *Runtime) SendDocumentToPrincipal(ctx context.Context, principal PrincipalID, document Document, opts DeliveryOptions) ([]SentMessage, error) {
	if err := document.Validate(); err != nil {
		return nil, err
	}
	ordered, err := r.orderedBindings(ctx, principal, opts)
	if err != nil {
		return nil, err
	}
	var sent []SentMessage
	var errs error
	for _, binding := range ordered {
		msg, err := r.SendDocument(ctx, Address{
			Platform:       binding.Platform,
			RemoteUserID:   binding.RemoteUserID,
			ConversationID: binding.ConversationID,
		}, document)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s: %w", binding.Platform, err))
			continue
		}
		sent = append(sent, msg)
		if !opts.Fanout {
			return sent, nil
		}
	}
	if len(sent) > 0 {
		return sent, errs
	}
	return nil, errs
}
