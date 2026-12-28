package video

import (
	"math/bits"
	"slices"
)

// ---- WebM and MKV ----

// Names of the elements, as in RFC 9559.
const (
	idVoid, idCRC                                   = 0xEC, 0xBF
	idSegment                                       = 0x18538067
	idSeekHead, idInfo, idTracks, idCues, idCluster = 0x114D9B74, 0x1549A966, 0x1654AE6B, 0x1C53BB6B, 0x1F43B675
	idScale, idDuration, idMuxer, idWriter, idDate  = 0x2AD7B1, 0x4489, 0x4D80, 0x5741, 0x4461
	idTrack, idNumber, idType, idName, idVideo      = 0xAE, 0xD7, 0x83, 0x536E, 0xE0
	idWidth, idHeight                               = 0xB0, 0xBA
	idTime, idPosition, idPrevSize                  = 0xE7, 0xA7, 0xAB
	idSimpleBlock, idGroup, idBlock                 = 0xA3, 0xA0, 0xA1
)

type element struct {
	id            uint64
	at, body, end int64
	open          bool // the length is not known: a live recording
}

// number reads a number of variable length; the name of an element keeps its marker.
func (c *cleaner) number(at int64, marker bool, most int) (v uint64, n int, err error) {
	b, err := c.bytes(at, 1)
	if err != nil {
		return 0, 0, err
	}
	if n = bits.LeadingZeros8(b[0]) + 1; n > most {
		return 0, 0, ErrFormat
	}
	if b, err = c.bytes(at, n); err != nil {
		return 0, 0, err
	}
	if !marker {
		b[0] &^= 1 << (8 - n)
	}
	for _, x := range b {
		v = v<<8 | uint64(x)
	}
	return v, n, nil
}

func (c *cleaner) element(at, end int64) (element, error) {
	id, n, err := c.number(at, true, 4)
	if err != nil {
		return element{}, err
	}
	long, m, err := c.number(at+int64(n), false, 8)
	if err != nil {
		return element{}, err
	}
	e := element{id: id, at: at, body: at + int64(n+m), end: end}
	if long == 1<<(7*m)-1 {
		e.open = true
		return e, nil
	}
	if e.body > end || long > uint64(end-e.body) {
		return e, errCut
	}
	e.end = e.body + int64(long)
	return e, nil
}

// void turns an element into free space of the same length.
func (c *cleaner) void(e element) error {
	if e.open {
		return ErrFormat
	}
	if err := c.remove(e.body, e.end); err != nil {
		return err
	}
	n := min(e.body-e.at-1, 8) // bytes for the length
	long := uint64(e.end - e.at - 1 - n)
	h := make([]byte, 1+n)
	h[0] = idVoid
	for i := n; i > 0; i-- {
		h[i] = byte(long)
		long >>= 8
	}
	h[1] |= 1 << (8 - n)
	_, err := c.WriteAt(h, e.at)
	return err
}

func (c *cleaner) each(e element, do func(element) error) error {
	if e.open {
		return ErrFormat
	}
	for at := e.body; at < e.end; {
		in, err := c.element(at, e.end)
		if err != nil || in.open {
			return ErrFormat
		}
		if err := do(in); err != nil {
			return err
		}
		at = in.end
	}
	return nil
}

func (c *cleaner) value(e element) (v uint64, err error) {
	b, err := c.bytes(e.body, int(min(e.end-e.body, 8)))
	for _, x := range b {
		v = v<<8 | uint64(x)
	}
	return v, err
}

func (c *cleaner) mkv() error {
	head, err := c.element(0, c.size)
	if err != nil || head.open {
		return ErrFormat
	}
	seg, err := c.element(head.end, c.size)
	if err != nil && err != errCut || seg.id != idSegment {
		return ErrFormat
	}
	tracks, media := false, false
	for at := seg.body; at < seg.end; {
		e, err := c.element(at, seg.end)
		if err != nil { // cut off: what there is may still play
			if !tracks || !media {
				return ErrFormat
			}
			if e.id != idCluster && e.id != idSimpleBlock && e.id != idGroup {
				return c.cut(at)
			}
			return nil
		}
		switch e.id {
		case idCluster:
			if media = true; e.open { // what is in it follows here
				at = e.body
				continue
			}
			if len(c.gone) > 0 {
				err = c.each(e, c.block)
			}
		case idSimpleBlock, idGroup:
			err = c.block(e)
		case idTime, idPosition, idPrevSize, idSeekHead, idCues:
		case idInfo:
			err = c.each(e, c.about)
		case idTracks:
			tracks = true
			err = c.each(e, c.track)
		default: // tags, attachments, chapters
			err = c.void(e)
		}
		if err != nil {
			return err
		}
		at = e.end
	}
	if !tracks {
		return ErrFormat
	}
	if seg.end < c.size {
		return c.cut(seg.end)
	}
	return nil
}

func (c *cleaner) about(e element) error {
	switch e.id {
	case idScale, idDuration:
		return nil
	case idMuxer, idWriter: // must be there, but may be empty
		had, err := c.wipe(e.body, e.end)
		c.found["software"] = c.found["software"] || had
		return err
	case idDate:
		c.found["date"] = true
	}
	return c.void(e)
}

func (c *cleaner) track(e element) error {
	if e.id != idTrack {
		return c.void(e)
	}
	var number, kind uint64
	err := c.each(e, func(in element) (err error) {
		switch in.id {
		case idNumber:
			number, err = c.value(in)
		case idType:
			kind, err = c.value(in)
		}
		return err
	})
	if err != nil {
		return err
	}
	if kind != 1 && kind != 2 { // not picture or sound
		c.gone = append(c.gone, number)
		return c.void(e)
	}
	return c.each(e, func(in element) error {
		switch in.id {
		case idName, idCRC:
			return c.void(in)
		case idVideo:
			if c.info.Width > 0 {
				return nil
			}
			return c.each(in, func(in element) error {
				v, err := c.value(in)
				switch in.id {
				case idWidth:
					c.info.Width = int(min(v, 1<<16))
				case idHeight:
					c.info.Height = int(min(v, 1<<16))
				}
				return err
			})
		}
		return nil
	})
}

// block takes out what belongs to a track that is gone.
func (c *cleaner) block(e element) error {
	in := e
	if e.id == idGroup {
		if err := c.each(e, func(b element) error {
			if b.id == idBlock {
				in = b
			}
			return nil
		}); err != nil {
			return err
		}
	} else if e.id != idSimpleBlock {
		return nil
	}
	if len(c.gone) == 0 || in.id == idGroup {
		return nil
	}
	n, _, err := c.number(in.body, false, 8)
	if err != nil {
		return err
	}
	if slices.Contains(c.gone, n) {
		return c.void(e)
	}
	return nil
}
