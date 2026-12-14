package busbip

import "testing"

func TestSpeedOrDefault(t *testing.T) {
	if got := Speed(0).OrDefault(); got != SpeedFull {
		t.Errorf("Speed(0).OrDefault() = %d, want SpeedFull(%d)", got, SpeedFull)
	}
	if got := SpeedHigh.OrDefault(); got != SpeedHigh {
		t.Errorf("SpeedHigh.OrDefault() = %d, want %d", got, SpeedHigh)
	}
}

func TestAdjustEndpointForSpeed(t *testing.T) {
	tests := []struct {
		name     string
		ep       EndpointDesc
		speed    Speed
		wantSize uint16
	}{
		{"bulk full speed unchanged", EndpointDesc{TransferType: TransferBulk, MaxPacketSize: 64}, SpeedFull, 64},
		{"bulk high speed bumped", EndpointDesc{TransferType: TransferBulk, MaxPacketSize: 64}, SpeedHigh, 512},
		{"interrupt high speed unchanged", EndpointDesc{TransferType: TransferInterrupt, MaxPacketSize: 8}, SpeedHigh, 8},
		{"iso high speed unchanged", EndpointDesc{TransferType: TransferIsochronous, MaxPacketSize: 1023}, SpeedHigh, 1023},
		{"bulk default speed unchanged", EndpointDesc{TransferType: TransferBulk, MaxPacketSize: 64}, 0, 64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AdjustEndpointForSpeed(tt.ep, tt.speed)
			if got.MaxPacketSize != tt.wantSize {
				t.Errorf("MaxPacketSize = %d, want %d", got.MaxPacketSize, tt.wantSize)
			}
		})
	}
}

func TestWireInterval(t *testing.T) {
	tests := []struct {
		name  string
		ep    EndpointDesc
		speed Speed
		want  uint8
	}{
		{"full speed verbatim", EndpointDesc{TransferType: TransferInterrupt, Interval: 10}, SpeedFull, 10},
		{"high speed bulk verbatim", EndpointDesc{TransferType: TransferBulk, Interval: 0}, SpeedHigh, 0},
		{"high speed 1ms interrupt", EndpointDesc{TransferType: TransferInterrupt, Interval: 1}, SpeedHigh, 4}, // 8 microframes = 2^3 -> bInterval 4
		{"high speed iso 1ms", EndpointDesc{TransferType: TransferIsochronous, Interval: 1}, SpeedHigh, 4},     // 1 ms iso
		{"high speed 8ms interrupt", EndpointDesc{TransferType: TransferInterrupt, Interval: 8}, SpeedHigh, 7}, // 64 microframes = 2^6 -> bInterval 7
		{"high speed zero interval", EndpointDesc{TransferType: TransferInterrupt, Interval: 0}, SpeedHigh, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WireInterval(tt.ep, tt.speed); got != tt.want {
				t.Errorf("WireInterval = %d, want %d", got, tt.want)
			}
		})
	}
}
