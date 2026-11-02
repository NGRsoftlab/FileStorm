package generator

import "os"

func (g *Generator) SetOutputObserver(observer func(string, string, string, bool)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.outputObserver = observer
}

// Read size through the open descriptor: consumers may already have moved the file.
func (g *Generator) finishFile(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	g.recordFile(info.Size())
	return nil
}

func (g *Generator) recordFile(size int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.completedFiles++
	g.completedBytes += uint64(size)
}

// Metrics returns monotonic successful-output counters, including removed files.
func (g *Generator) Metrics() (files, bytes uint64, target float64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, task := range g.tasks {
		if task.Status == "running" {
			target += float64(task.RatePerMinute)
		}
	}
	return g.completedFiles, g.completedBytes, target
}
