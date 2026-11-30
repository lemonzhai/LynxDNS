//go:build !linux

package programupdate

import (
	"errors"
	"io"
)

func (s Service) lock() (io.Closer, error) {
	return nil, errors.New("此平台没有内置升级执行器")
}
func (s Service) launch(string) error { return errors.New("此平台没有内置升级执行器") }
func (s Service) Run(string) error    { return errors.New("此平台没有内置升级执行器") }
func (s Service) Recover() error      { return nil }
func syncDirectory(string) error      { return nil }
