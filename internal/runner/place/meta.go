package place

import (
	"fmt"
	"io"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// metaMost is the most a metadata file git keeps (a ref, HEAD, a gitdir
// file) is read to: past it, the file is refused, never read whole.
const metaMost = 64 << 10

// readMeta reads a metadata file git keeps: never through a link at its
// last component, never a pipe or a device, at most most bytes.
func readMeta(path string, most int64) ([]byte, error) {
	f, err := system.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if st.Size() > most {
		return nil, fmt.Errorf("%s holds more than %d bytes", path, most)
	}
	data, err := io.ReadAll(io.LimitReader(f, most+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > most {
		return nil, fmt.Errorf("%s holds more than %d bytes", path, most)
	}
	return data, nil
}
