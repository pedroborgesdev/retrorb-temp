package main

import (
	"archive/zip"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	var (
		flagStub    = flag.String("stub", "", "path to stub executable")
		flagDir     = flag.String("dir", "", "path to directory to pack")
		flagOut     = flag.String("out", "", "path to output SFX executable")
		flagVersion = flag.String("version", "0.1.3", "embedded application version")
	)
	flag.Parse()

	stubPath := strings.TrimSpace(*flagStub)
	srcDir := strings.TrimSpace(*flagDir)
	outPath := strings.TrimSpace(*flagOut)
	version := strings.TrimSpace(*flagVersion)
	if stubPath == "" || srcDir == "" || outPath == "" {
		fmt.Fprintln(os.Stderr, "Uso: pack --stub <exe> --dir <pasta> --out <destino> --version <versao>")
		os.Exit(1)
	}

	stubInfo, err := os.Stat(stubPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro ao ler stub %s: %v\n", stubPath, err)
		os.Exit(1)
	}
	stubSize := stubInfo.Size()

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "Erro ao criar diretório de saída: %v\n", err)
		os.Exit(1)
	}

	tmpOut := outPath + ".tmp"
	outFile, err := os.OpenFile(tmpOut, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro ao criar arquivo de saída %s: %v\n", tmpOut, err)
		os.Exit(1)
	}

	cleanupTmp := func(msg string, args ...any) {
		_ = outFile.Close()
		_ = os.Remove(tmpOut)
		fmt.Fprintf(os.Stderr, msg+"\n", args...)
		os.Exit(1)
	}

	stubFile, err := os.Open(stubPath)
	if err != nil {
		cleanupTmp("Erro ao abrir stub %s: %v", stubPath, err)
	}
	if _, err := io.Copy(outFile, stubFile); err != nil {
		_ = stubFile.Close()
		cleanupTmp("Erro ao copiar stub: %v", err)
	}
	_ = stubFile.Close()

	zw := zip.NewWriter(outFile)
	zw.SetOffset(stubSize)
	if err := zw.SetComment(fmt.Sprintf("retrorb-stub-size=%d;version=%s", stubSize, version)); err != nil {
		cleanupTmp("Erro ao definir comentário do zip: %v", err)
	}

	absDir, err := filepath.Abs(srcDir)
	if err != nil {
		cleanupTmp("Erro ao resolver pasta origem: %v", err)
	}

	fileCount := 0
	walkErr := filepath.WalkDir(absDir, func(currentPath string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.IsDir() {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil {
			return iErr
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, rErr := filepath.Rel(absDir, currentPath)
		if rErr != nil {
			return rErr
		}
		relSlash := filepath.ToSlash(rel)

		hdr, hErr := zip.FileInfoHeader(info)
		if hErr != nil {
			return hErr
		}
		hdr.Name = relSlash
		hdr.Method = zip.Deflate

		w, cErr := zw.CreateHeader(hdr)
		if cErr != nil {
			return cErr
		}
		f, oErr := os.Open(currentPath)
		if oErr != nil {
			return oErr
		}
		_, copyErr := io.Copy(w, f)
		_ = f.Close()
		if copyErr != nil {
			return copyErr
		}
		fileCount++
		return nil
	})
	if walkErr != nil {
		cleanupTmp("Erro ao empacotar arquivos: %v", walkErr)
	}
	if fileCount == 0 {
		cleanupTmp("Nenhum arquivo encontrado em %s", absDir)
	}

	if err := zw.Close(); err != nil {
		cleanupTmp("Erro ao finalizar zip: %v", err)
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(tmpOut)
		fmt.Fprintf(os.Stderr, "Erro ao fechar %s: %v\n", tmpOut, err)
		os.Exit(1)
	}

	_ = os.Remove(outPath)
	if err := os.Rename(tmpOut, outPath); err != nil {
		_ = os.Remove(tmpOut)
		fmt.Fprintf(os.Stderr, "Erro ao mover arquivo final %s: %v\n", outPath, err)
		os.Exit(1)
	}

	finalInfo, _ := os.Stat(outPath)
	var finalSize int64
	if finalInfo != nil {
		finalSize = finalInfo.Size()
	}
	fmt.Printf("SFX empacotado: %s (%d arquivos, stub=%.2f MB, total=%.2f MB)\n",
		outPath, fileCount, float64(stubSize)/(1024*1024), float64(finalSize)/(1024*1024))
}
