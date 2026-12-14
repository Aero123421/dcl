package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/x/term"
)

// parseScan already requires --allow-cloud. Approve only this in-memory
// snapshot. Never read an answer from a draft, pipeline or automation.
func approveBatch(o scanOptions, v viewFlags, paths []string, files []draftInput, selection string) error {
	if o.dry || v.confirm == selection {
		return nil
	}
	if v.confirm != "" {
		return errors.New(tr("対象または設定が変わりました。--dry-run で再確認し、--confirm-files に新しい値を指定してください。", "Selection or settings changed. Repeat --dry-run to get a new --confirm-files value."))
	}
	if o.json || v.quiet || v.html || v.preset == "-" || slices.Contains(paths, "-") || os.Getenv("CI") != "" || !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stderr.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return errors.New(tr("一括送信には --dry-run で対象を確認し、--allow-cloud --confirm-files SHA256 を指定してください。", "For a cloud batch, preview with --dry-run then use --allow-cloud --confirm-files SHA256, or use one explicit file."))
	}
	return confirmBatch(os.Stdin, os.Stderr, o, files)
}

func confirmBatch(in io.Reader, out io.Writer, o scanOptions, files []draftInput) error {
	var preview strings.Builder
	fmt.Fprintf(&preview, tr("\n送信先  %s  ·  %s\n", "\nDestination  %s  ·  %s\n"), tuiLabel(o.provider), o.model)
	for _, f := range files {
		fmt.Fprintf(&preview, "  %q  (%d B)\n", f.path, len(f.data))
	}
	fmt.Fprintf(&preview, tr("原稿 %d 件の本文・周辺文と質問を送信します。最大 %d リクエスト。\n今回だけ送信しますか？  y で送信 / Enter で中止  ", "Send text, surrounding context and questions from %d files. Up to %d requests.\nSend once?  y to send / Enter to cancel  "), len(files), o.maxR)
	if _, err := io.WriteString(out, preview.String()); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(in, 32)).ReadString('\n')
	if ans := strings.ToLower(strings.TrimSpace(line)); err != nil || ans != "y" && ans != "yes" {
		return errors.New(tr("送信を中止しました。原稿は送信していません。", "Cancelled. No text sent."))
	}
	return nil
}
