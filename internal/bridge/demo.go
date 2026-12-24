package bridge

import (
	"context"
	"fmt"
	"io"
)

// Demo never invokes an external command. Its parent IDs are the request IDs.
type Demo struct{ Out io.Writer }

func (Demo) Name() string { return "demo" }
func (d Demo) Send(_ context.Context, t Target, text, id string) (Receipt, *Result) {
	fmt.Fprintf(d.Out, "[demo] %s → %q %q\n", id, t.Name, text)
	return Receipt{ID: id, Chat: "local"}, nil
}
func (Demo) MaxFileBytes() int { return FileLimit }
func (d Demo) SendFile(_ context.Context, t Target, file File, id string) (Receipt, *Result) {
	fmt.Fprintf(d.Out, "[demo] %s → %q (%d bytes)\n", id, t.Name, len(file.Data))
	return Receipt{ID: id, Chat: "local"}, nil
}
func (Demo) Listen(ctx context.Context, ready func(), receive func(Event)) error {
	ready()
	<-ctx.Done()
	return ctx.Err()
}
