// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"encoding/binary"
	"sync"

	"github.com/bitebait/otz/internal/tools"
)

// SendFlags is a snapshot taken when a frame is queued.
type SendFlags struct {
	Raw      bool // Unframed XML status response.
	Encrypt  bool
	Checksum bool
	Key      [4]uint32
}

// OutputMessage is a pooled frame that reserves header bytes before the body.
type OutputMessage struct {
	NetworkMessage
	start  uint16
	latin1 bool // This frame converts display text. Pooled frames start clear.
}

var outputPool = sync.Pool{New: func() any {
	o := &OutputMessage{}
	o.Free()
	return o
}}

// GetOutputMessage takes a cleared message from the pool.
func GetOutputMessage() *OutputMessage {
	o := outputPool.Get().(*OutputMessage)
	o.Free()
	return o
}

// Release returns the message to the pool and invalidates its contents.
func (o *OutputMessage) Release() {
	if o != nil {
		outputPool.Put(o)
	}
}

// Free resets the header cursor, the body, and the text-encoding flag so the buffer can be filled again. It does not return the message to the pool.
func (o *OutputMessage) Free() {
	o.start = CryptoHeaderSize
	o.latin1 = false
	o.Reset()
}

// SetClientLatin1 selects ISO-8859-1 conversion for later EncodeText and PutText calls on this frame.
func (o *OutputMessage) SetClientLatin1(enabled bool) { o.latin1 = enabled }

// ClientLatin1 reports whether this frame converts display text.
func (o *OutputMessage) ClientLatin1() bool { return o.latin1 }

// EncodeText converts s when this frame is in Latin-1 mode.
func (o *OutputMessage) EncodeText(s string) string { return EncodeClientText(s, o.latin1) }

// PutText writes s after the frame's text conversion. PutString stays a raw copy.
func (o *OutputMessage) PutText(s string) { o.PutString(o.EncodeText(s)) }

// NameBytes is the identity field for this frame.
// Latin-1 writes the strict projection when the name fits, and the stored
// bytes when it does not. Raw returns s. Display fallbacks are not applied.
func (o *OutputMessage) NameBytes(s string) string {
	if !o.latin1 {
		return s
	}
	if wire, ok := tools.ProjectClientName(s); ok {
		return wire
	}
	return s
}

func (o *OutputMessage) addHeader16(v uint16) {
	if int(o.start)-2 < 0 {
		return
	}
	o.start -= 2
	binary.LittleEndian.PutUint16(o.buf[o.start:], v)
	o.size += 2
}

func (o *OutputMessage) addHeader32(v uint32) {
	if int(o.start)-4 < 0 {
		return
	}
	o.start -= 4
	binary.LittleEndian.PutUint32(o.buf[o.start:], v)
	o.size += 4
}

// OutputBuffer aliases the framed bytes in pooled storage, from the header through the written length.
func (o *OutputMessage) OutputBuffer() []byte {
	return o.buf[o.start : int(o.start)+int(o.size)]
}

// WireSize is the framed length Finish would write for flags.
// It does not encrypt, checksum, pad the buffer, or move the header cursor.
// The result stays within MaxSize.
func (o *OutputMessage) WireSize(f SendFlags) uint16 {
	if o == nil {
		return 0
	}
	if f.Raw {
		return o.Size()
	}
	n := int(o.Size()) + 2
	if f.Encrypt && n%8 != 0 {
		n += 8 - n%8
	}
	if f.Checksum {
		n += 6
	}
	if n > MaxSize {
		n = MaxSize
	}
	if n < 0 {
		n = 0
	}
	return uint16(n)
}

// Finish returns a view valid until Release. Reserved space guarantees room for XTEA padding.
func (o *OutputMessage) Finish(f SendFlags) []byte {
	if f.Raw {
		return o.OutputBuffer()
	}
	o.addHeader16(o.size)
	if f.Encrypt {
		n := int(o.size)
		if n%8 != 0 {
			pad := 8 - n%8
			at := int(o.start) + int(o.size) // Equal to the cursor until headers are prepended.
			for i := 0; i < pad; i++ {
				o.buf[at+i] = 0x33
			}
			o.size += uint16(pad)
		}
		XTEAEncryptBlocks(o.OutputBuffer(), f.Key)
	}
	if f.Checksum {
		o.addHeader32(AdlerChecksum(o.OutputBuffer()))
		o.addHeader16(o.size)
	}
	return o.OutputBuffer()
}
