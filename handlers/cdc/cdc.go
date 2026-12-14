// Package cdc implements USB CDC (Communications Device Class) handlers.
// Shared constants and descriptor builders used by ACM, ECM, and other
// CDC subclass implementations.

package cdc

import "busbip"

// CDC functional descriptor type.
const csInterface = 0x24

// CDC functional descriptor subtypes.
const (
	cdcHeader         = 0x00
	cdcCallManagement = 0x01
	cdcACM            = 0x02
	cdcUnion          = 0x06
	cdcEthernet       = 0x0F
)

// headerFuncDesc returns a 5-byte CDC Header Functional Descriptor (bcdCDC 1.10).
func headerFuncDesc() []byte {
	return []byte{5, csInterface, cdcHeader, 0x10, 0x01}
}

// unionFuncDesc returns a 5-byte CDC Union Functional Descriptor.
func unionFuncDesc(controlIface, dataIface uint8) []byte {
	return []byte{5, csInterface, cdcUnion, controlIface, dataIface}
}

// cdcIAD returns an 8-byte Interface Association Descriptor for a
// 2-interface CDC function with the given subclass and protocol.
func cdcIAD(subClass, protocol uint8) []byte {
	return []byte{
		8,                  // bLength
		busbip.DescTypeIAD, // bDescriptorType
		0,                  // bFirstInterface
		2,                  // bInterfaceCount
		0x02,               // bFunctionClass (CDC)
		subClass,           // bFunctionSubClass
		protocol,           // bFunctionProtocol
		0,                  // iFunction
	}
}
