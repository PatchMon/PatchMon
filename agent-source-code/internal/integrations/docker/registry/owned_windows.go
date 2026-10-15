package registry

import "errors"

func readOwnedRegularFile(_ string, _ uint32, _ int64) ([]byte, error) {
	return nil, errors.New("unsupported on Windows")
}
