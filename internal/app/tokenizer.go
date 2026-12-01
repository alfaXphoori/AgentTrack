package app

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/pkoukk/tiktoken-go"
)

// cl100kBase is OpenAI's cl100k_base rank table (see assets/README.md).
// Without it, tiktoken-go downloads the table on first use, which needs
// network access and contacts a third party every time the cache is cold.
//
//go:embed assets/cl100k_base.tiktoken
var cl100kBase []byte

// embeddedBpeLoader serves cl100k_base from the binary. Other encodings are
// not used by AgentTrack and are reported as unavailable instead of being
// downloaded.
type embeddedBpeLoader struct{}

func (embeddedBpeLoader) LoadTiktokenBpe(file string) (map[string]int, error) {
	if path.Base(file) != "cl100k_base.tiktoken" {
		return nil, fmt.Errorf("encoding %s is not embedded", path.Base(file))
	}
	ranks := make(map[string]int, 100_256)
	for _, line := range strings.Split(string(cl100kBase), "\n") {
		if line == "" {
			continue
		}
		token, rank, ok := strings.Cut(line, " ")
		if !ok {
			return nil, fmt.Errorf("malformed rank line %q", line)
		}
		raw, err := base64.StdEncoding.DecodeString(token)
		if err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(rank)
		if err != nil {
			return nil, err
		}
		ranks[string(raw)] = n
	}
	return ranks, nil
}

func init() {
	tiktoken.SetBpeLoader(embeddedBpeLoader{})
}
