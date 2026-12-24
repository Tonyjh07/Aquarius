package backup

import (
	"bufio"
	"io"
	"math/bits"
)

// gear 表由固定种子生成，保证跨版本分块边界稳定（同一内容永远切成同一批块）。
var fastCDCGEAR [256]uint64

func init() {
	x := uint64(0x9e3779b97f4a7c15)
	for i := range fastCDCGEAR {
		// splitmix64
		x += 0x9e3779b97f4a7c15
		z := x
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		fastCDCGEAR[i] = z ^ (z >> 31)
	}
}

// chunker 流式 FastCDC 切块器：每次返回下一个块，不把整文件读进内存。
type chunker struct {
	r             *bufio.Reader
	min, avg, max int
	maskS, maskL  uint64
	buf           []byte
	done          bool
}

func newChunker(r io.Reader, c Chunking) *chunker {
	avgBits := bits.Len(uint(c.Avg - 1))
	if avgBits < 2 {
		avgBits = 2
	}
	maskS := uint64(1)<<(avgBits+2) - 1
	maskL := uint64(1)<<(avgBits-2) - 1
	return &chunker{
		r: bufio.NewReaderSize(r, c.Max), min: c.Min, avg: c.Avg, max: c.Max,
		maskS: maskS, maskL: maskL, buf: make([]byte, 0, c.Max),
	}
}

// next 返回下一个块；EOF 后返回 (nil, io.EOF)。
func (c *chunker) next() ([]byte, error) {
	if c.done {
		return nil, io.EOF
	}
	c.buf = c.buf[:0]
	for len(c.buf) < c.min {
		b, err := c.r.ReadByte()
		if err == io.EOF {
			c.done = true
			if len(c.buf) == 0 {
				return nil, io.EOF
			}
			return c.buf, nil
		}
		if err != nil {
			return nil, err
		}
		c.buf = append(c.buf, b)
	}
	var fp uint64
	for len(c.buf) < c.max {
		b, err := c.r.ReadByte()
		if err == io.EOF {
			c.done = true
			return c.buf, nil
		}
		if err != nil {
			return nil, err
		}
		c.buf = append(c.buf, b)
		fp = (fp << 1) + fastCDCGEAR[b]
		mask := c.maskS
		if len(c.buf) >= c.avg {
			mask = c.maskL
		}
		if fp&mask == 0 {
			return c.buf, nil
		}
	}
	return c.buf, nil
}
