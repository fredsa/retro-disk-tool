package lha

import "fmt"

// crc16IBM computes the CRC-16/ARC (polynomial 0xA001, init 0) used by LHA.
func crc16IBM(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = (crc >> 1) ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

type bitReader struct {
	data []byte
	pos  int
	buf  uint32
	bits int
}

func (br *bitReader) fill(n int) {
	for br.bits < n {
		var b byte
		if br.pos < len(br.data) {
			b = br.data[br.pos]
			br.pos++
		}
		br.buf = (br.buf << 8) | uint32(b)
		br.bits += 8
	}
}

func (br *bitReader) peek(n int) uint16 {
	if n == 0 {
		return 0
	}
	br.fill(n)
	return uint16((br.buf >> uint(br.bits-n)) & ((1 << uint(n)) - 1))
}

func (br *bitReader) skip(n int) {
	br.fill(n)
	br.bits -= n
}

func (br *bitReader) readBits(n int) uint16 {
	v := br.peek(n)
	br.bits -= n
	return v
}

type huffTree struct {
	tableBits int
	table     []uint16
	left      []uint16
	right     []uint16
	lengths   []byte
}

func buildHuffTree(lengths []byte, tableBits int) (*huffTree, error) {
	n := len(lengths)
	var count [17]uint16
	for _, l := range lengths {
		if int(l) > 16 {
			return nil, fmt.Errorf("invalid Huffman code length %d", l)
		}
		count[l]++
	}
	var start [18]uint16
	for i := 1; i <= 16; i++ {
		start[i+1] = start[i] + (count[i] << uint(16-i))
	}
	if start[17] != 0 {
		return nil, fmt.Errorf("bad Huffman table")
	}

	tableSize := 1 << uint(tableBits)
	table := make([]uint16, tableSize)
	left := make([]uint16, 2*n+2)
	right := make([]uint16, 2*n+2)
	jutbits := uint(16 - tableBits)
	var weight [17]uint16
	for i := 1; i <= tableBits; i++ {
		start[i] >>= jutbits
		weight[i] = 1 << uint(tableBits-i)
	}
	for i := tableBits + 1; i <= 16; i++ {
		weight[i] = 1 << uint(16-i)
	}

	avail := uint16(n)
	mask := uint16(1 << uint(15-tableBits))
	for ch := 0; ch < n; ch++ {
		l := int(lengths[ch])
		if l == 0 {
			continue
		}
		nextCode := start[l] + weight[l]
		if l <= tableBits {
			for i := int(start[l]); i < int(nextCode) && i < tableSize; i++ {
				table[i] = uint16(ch)
			}
		} else {
			k := start[l]
			p := &table[k>>jutbits]
			i := l - tableBits
			for i != 0 {
				if *p == 0 {
					left[avail] = 0
					right[avail] = 0
					*p = avail
					avail++
				}
				if k&mask != 0 {
					p = &right[*p]
				} else {
					p = &left[*p]
				}
				k <<= 1
				i--
			}
			*p = uint16(ch)
		}
		start[l] = nextCode
	}
	return &huffTree{
		tableBits: tableBits,
		table:     table,
		left:      left,
		right:     right,
		lengths:   lengths,
	}, nil
}

func (ht *huffTree) decode(br *bitReader) uint16 {
	if ht == nil {
		return 0
	}
	j := ht.table[br.peek(ht.tableBits)]
	if int(j) < len(ht.lengths) {
		br.skip(int(ht.lengths[j]))
		return j
	}
	mask := uint16(1 << uint(15-ht.tableBits))
	bits := br.peek(16)
	for int(j) >= len(ht.lengths) {
		if bits&mask != 0 {
			j = ht.right[j]
		} else {
			j = ht.left[j]
		}
		mask >>= 1
	}
	br.skip(int(ht.lengths[j]))
	return j
}

// decodeLH decompresses -lh4-, -lh5-, -lh6-, or -lh7- streams.
func decodeLH(packed []byte, origSize, dicBit, pBit int) ([]byte, error) {
	const (
		nc        = 510
		nt        = 19
		tBit      = 5
		cBit      = 9
		threshold = 3
	)
	np := dicBit + 1
	dicSize := 1 << uint(dicBit)
	dicMask := dicSize - 1
	window := make([]byte, dicSize)
	winPos := 0

	br := &bitReader{data: packed}
	out := make([]byte, 0, origSize)

	readPTLen := func(nn, nbit, iSpecial int) (*huffTree, uint16, bool, error) {
		n := int(br.readBits(nbit))
		if n == 0 {
			c := br.readBits(nbit)
			return nil, c, true, nil
		}
		if n > nn {
			return nil, 0, false, fmt.Errorf("invalid PT table size %d", n)
		}
		lengths := make([]byte, nn)
		i := 0
		for i < n {
			c := int(br.peek(3))
			if c == 7 {
				br.skip(3)
				for br.readBits(1) == 1 {
					c++
				}
			} else {
				br.skip(3)
			}
			lengths[i] = byte(c)
			i++
			if i == iSpecial {
				skip := int(br.readBits(2))
				for skip > 0 && i < nn {
					lengths[i] = 0
					i++
					skip--
				}
			}
		}
		tree, err := buildHuffTree(lengths, 8)
		return tree, 0, false, err
	}

	readCLen := func(ptTree *huffTree, ptConst uint16, ptIsConst bool) (*huffTree, uint16, bool, error) {
		n := int(br.readBits(cBit))
		if n == 0 {
			c := br.readBits(cBit)
			return nil, c, true, nil
		}
		if n > nc {
			return nil, 0, false, fmt.Errorf("invalid C table size %d", n)
		}
		lengths := make([]byte, nc)
		i := 0
		for i < n {
			var c uint16
			if ptIsConst {
				c = ptConst
			} else {
				c = ptTree.decode(br)
			}
			if c <= 2 {
				var skip int
				switch c {
				case 0:
					skip = 1
				case 1:
					skip = int(br.readBits(4)) + 3
				case 2:
					skip = int(br.readBits(cBit)) + 20
				}
				for skip > 0 && i < nc {
					lengths[i] = 0
					i++
					skip--
				}
			} else {
				lengths[i] = byte(c - 2)
				i++
			}
		}
		tree, err := buildHuffTree(lengths, 12)
		return tree, 0, false, err
	}

	var (
		blockSize uint16
		cTree     *huffTree
		cConst    uint16
		cIsConst  bool
		pTree     *huffTree
		pConst    uint16
		pIsConst  bool
	)

	for len(out) < origSize {
		if blockSize == 0 {
			blockSize = br.readBits(16)
			ptTree, ptConst, ptIsConst, err := readPTLen(nt, tBit, 3)
			if err != nil {
				return nil, err
			}
			cTree, cConst, cIsConst, err = readCLen(ptTree, ptConst, ptIsConst)
			if err != nil {
				return nil, err
			}
			pTree, pConst, pIsConst, err = readPTLen(np, pBit, -1)
			if err != nil {
				return nil, err
			}
		}
		blockSize--

		var c uint16
		if cIsConst {
			c = cConst
		} else {
			c = cTree.decode(br)
		}

		if c < 256 {
			b := byte(c)
			out = append(out, b)
			window[winPos] = b
			winPos = (winPos + 1) & dicMask
		} else {
			length := int(c) - 256 + threshold
			var p uint16
			if pIsConst {
				p = pConst
			} else {
				p = pTree.decode(br)
			}
			var dist int
			if p == 0 {
				dist = 0
			} else if p == 1 {
				dist = 1
			} else {
				dist = (1 << (p - 1)) + int(br.readBits(int(p-1)))
			}
			src := (winPos - dist - 1) & dicMask
			for i := 0; i < length && len(out) < origSize; i++ {
				b := window[src]
				src = (src + 1) & dicMask
				out = append(out, b)
				window[winPos] = b
				winPos = (winPos + 1) & dicMask
			}
		}
	}
	return out, nil
}
