package busbip

import "testing"

func TestDefaultHandlerBulkReturnsError(t *testing.T) {
	h := &DefaultHandler{}
	_, err := h.HandleData(1, DirOut, []byte("data"))
	if err == nil {
		t.Error("expected error from default HandleData")
	}
}

func TestDefaultHandlerControlReturnsNil(t *testing.T) {
	h := &DefaultHandler{}
	data, err := h.HandleControl(SetupPacket{}, nil)
	if err != nil {
		t.Errorf("expected nil error, got %v", err)
	}
	if data != nil {
		t.Errorf("expected nil data, got %v", data)
	}
}
