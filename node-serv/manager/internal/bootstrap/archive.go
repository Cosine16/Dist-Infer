package bootstrap

import (
	"archive/zip"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

func ExtractZip(path, out string) error {
	archive, e := zip.OpenReader(path)
	if e != nil {
		return e
	}
	defer archive.Close()
	for _, entry := range archive.File {
		if !filepath.IsLocal(entry.Name) {
			return fs.ErrInvalid
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		target := filepath.Join(out, entry.Name)
		if e = os.MkdirAll(filepath.Dir(target), 0700); e != nil {
			return e
		}
		src, e := entry.Open()
		if e != nil {
			return e
		}
		dst, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if e != nil {
			src.Close()
			return e
		}
		_, e = io.Copy(dst, src)
		src.Close()
		closeErr := dst.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

var ReleaseHashes = map[string]string{
	"llmfit-v1.1.26-aarch64-unknown-linux-gnu.tar.gz": "017349a94614226b37a315e1557ec720b898a80d983bcd276a5af93503f93945",
	"llmfit-v1.1.26-x86_64-pc-windows-msvc.zip":       "5c6dfa8e7b8ab4e8bdd267f107b2f892eedfe02245eb5ef3e37503f1ae468173",
	"llmfit-v1.1.26-x86_64-unknown-linux-gnu.tar.gz":  "ff6960668b5394ecc7cb01df34855fa480122276badaaebb6c23eb1a936e5760",
	"llama-b13413-bin-ubuntu-arm64.tar.gz":            "2fe690eb887c4969c55c5706949dd9fbc6fff284404d7a87f30bd8cc5f4a9275",
	"llama-b13413-bin-ubuntu-vulkan-arm64.tar.gz":     "8254570f2d984f6af79acbca3c636ec40454bb14e5f9ceb266249e4a1aa9c269",
	"llama-b13413-bin-ubuntu-vulkan-x64.tar.gz":       "122e45419e8c7bd04f3bb5491df1ef05fb400bcc5a644277f069437d3304641e",
	"llama-b13413-bin-ubuntu-x64.tar.gz":              "2e0a573c6cd740e6a10cdd3b6accde95363b73ea7470706fc0134a09785f719f",
	"llama-b13413-bin-win-cpu-x64.zip":                "45d96dc05c6401bf543b2434da79616cd6bd4bfc51f573853abae9520df5641c",
	"llama-b13413-bin-win-vulkan-x64.zip":             "0589eba026e63050fb002850e841696dae23fc83a18f3f1f5596470d373217fd",
}
