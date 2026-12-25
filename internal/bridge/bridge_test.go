package bridge

import (
	"context"
	"io"
	"testing"
)

type pushOnly struct{ Channel }
type missingReceipt struct{ Demo }

func (missingReceipt) Send(context.Context, Target, string, string) (Receipt, *Result) {
	return Receipt{ID: "missing-chat"}, nil
}

func TestMissingReceiptNeverConfirmsDelivery(t *testing.T) {
	h := New(missingReceipt{Demo{io.Discard}}, "owner", true, nil)
	for _, r := range []Request{
		{Op: "send", To: "me", OneWay: true, Text: "note"},
	} {
		got := h.Do(context.Background(), r)
		if got.Code != "SEND_UNCONFIRMED" || got.Delivery != "uncertain" {
			t.Fatal(got)
		}
	}
}
