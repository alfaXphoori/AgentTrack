package copilotcli

import (
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/watch/watchtest"
)

func TestMain(m *testing.M) { watchtest.Main(m) }

func TestSourceLogsThroughEnv(t *testing.T) { watchtest.CheckLogsThroughEnv(t, Source) }
