package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/adf"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/apple2"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/atari"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/c64"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/disk"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/ibm"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/lha"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/terminal"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/util"
)

const version = "0.1.0"

func printHelp(w io.Writer) {
	fmt.Fprintln(w, "Retro Disk Tool (rdt) - Inspect retro computer archive disk formats.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  rdt -v | --version")
	fmt.Fprintln(w, "  rdt -h | --help")
	fmt.Fprintln(w, "  rdt terminal")
	fmt.Fprintln(w, "  rdt <file> [<dir>]                (list contents)")
	fmt.Fprintln(w, "  rdt <file> <path> [cmd ...]       (analyze a file inside <file>)")
	fmt.Fprintln(w, "  rdt <file> dump")
	fmt.Fprintln(w, "  rdt <file> boot [-d]")
	fmt.Fprintln(w, "  rdt <file> cat <path>")
	fmt.Fprintln(w, "  rdt <file> create [<format>] [<path> ...]")
	fmt.Fprintln(w, "  rdt <file> add <path> [<path> ...]")
	fmt.Fprintln(w, "  rdt <file> rm <path> [<path> ...]")
	fmt.Fprintln(w, "  rdt <file> mv <src> <dst>")
}

func printCreateHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  rdt <file> create [<format>] [<path> ...]")
}

func printAddHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  rdt <file> add <path> [<path> ...]")
}

func printRmHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  rdt <file> rm <path> [<path> ...]")
}

func printMvHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  rdt <file> mv <src> <dst>")
}

func printDumpHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  rdt <file> dump")
}

func printBootHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  rdt <file> boot [-d]")
}

func printCatHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  rdt <file> cat <path>")
}

func formatWithCommas[T int | int64 | uint | uint32 | uint64](n T) string {
	in := fmt.Sprintf("%d", n)
	var out []byte
	l := len(in)
	for i, c := range in {
		if i > 0 && (l-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, byte(c))
	}
	return string(out)
}

func formatFilename(name string) string {
	return fmt.Sprintf("%q", name)
}

func formatLabel(name string) string {
	if strings.Contains(name, " ") {
		return fmt.Sprintf("%q", name)
	}
	return name
}

// msysPathToWindows converts a Git Bash / MSYS2 drive path like "/c/Users/..."
// to "C:/Users/..." so Windows os.Open can open it when MSYS2 path conversion
// does not rewrite the argument (e.g. filenames containing quotes).
func msysPathToWindows(p string) (string, bool) {
	if len(p) >= 3 && p[0] == '/' && p[2] == '/' {
		drive := p[1]
		if (drive >= 'a' && drive <= 'z') || (drive >= 'A' && drive <= 'Z') {
			return strings.ToUpper(string(drive)) + ":" + p[2:], true
		}
	}
	return "", false
}

func openHostFile(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil && runtime.GOOS == "windows" {
		if winPath, ok := msysPathToWindows(path); ok {
			if wf, werr := os.Open(winPath); werr == nil {
				return wf, nil
			}
		}
	}
	return f, err
}

// nativeDiffers reports whether an entry's platform specific name rendering
// differs from its plain name (different text or any inverse / flashing).
func nativeDiffers(e disk.Entry) bool {
	if len(e.Native) == 0 {
		return false
	}
	for _, g := range e.Native {
		if g.Style != util.StyleNormal {
			return true
		}
	}
	return util.GlyphsString(e.Native) != e.Name
}

// printFormat prints the platform, image format and basic geometry.
func printFormat(w io.Writer, f *util.FormatInfo) {
	if f == nil {
		return
	}
	useColor := terminal.Detect(w).ANSI
	fmt.Fprintf(w, "%s\n", terminal.Colorize(useColor, terminal.BoldCyan, "Format:"))
	fmt.Fprintf(w, "  Platform:   %s\n", f.Platform)
	fmt.Fprintf(w, "  Image:      %s\n", f.Image)
	if f.Filesystem != "" {
		fmt.Fprintf(w, "  Filesystem: %s\n", f.Filesystem)
	}
	if f.Tracks > 0 {
		heads := "heads"
		if f.Heads == 1 {
			heads = "head"
		}
		fmt.Fprintf(w, "  Geometry:   %d tracks, %d %s, %s sectors/track, %d bytes/sector\n",
			f.Tracks, f.Heads, heads, f.Sectors, f.SectorSize)
	}
	for i, line := range strings.Split(f.Comment, "\n") {
		if f.Comment == "" {
			break
		}
		label := "Comment:"
		if i > 0 {
			label = ""
		}
		fmt.Fprintf(w, "  %-11s %s\n", label, line)
	}
	fmt.Fprintln(w)
}

// maxDirDepth guards against cyclic directory structures on corrupt disks.
const maxDirDepth = 32

// listRecursive expands the directories in entries (the contents of dir)
// depth first, naming each entry by its path relative to dir.
func listRecursive(dl disk.DirLister, dir string, entries []disk.Entry, depth int) ([]disk.Entry, error) {
	var out []disk.Entry
	for _, e := range entries {
		out = append(out, e)
		if !e.IsDir {
			continue
		}
		if depth >= maxDirDepth {
			return out, fmt.Errorf("directory %q nested too deeply", e.Name)
		}
		path := e.Name
		if dir != "" {
			path = dir + "/" + e.Name
		}
		sub, err := dl.ListDir(path)
		if err != nil {
			return out, err
		}
		sub, err = listRecursive(dl, path, sub, depth+1)
		for _, s := range sub {
			s.Name = e.Name + "/" + s.Name
			s.Native = nil
			out = append(out, s)
		}
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

func runLs(diskPath, dirPath string, stdout, stderr io.Writer) int {
	f, err := openHostFile(diskPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error opening disk image %q: %v\n", diskPath, err)
		return 1
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		fmt.Fprintf(stderr, "Error getting file info for %q: %v\n", diskPath, err)
		return 1
	}

	reader, err := disk.Open(diskPath, f, fi.Size())
	if err != nil {
		fmt.Fprintf(stderr, "Error reading disk image %q: %v\n", diskPath, err)
		return 1
	}

	return lsReader(reader, diskPath, strings.Trim(dirPath, `/\`), stdout, stderr)
}

func lsReader(reader disk.Reader, diskPath, dirPath string, stdout, stderr io.Writer) int {
	var entries []disk.Entry
	var err error
	if dirPath == "" {
		entries, err = reader.List()
	} else if dl, ok := reader.(disk.DirLister); ok {
		entries, err = dl.ListDir(dirPath)
	} else {
		err = fmt.Errorf("subdirectories are not supported for this disk format")
	}
	if err == nil {
		if dl, ok := reader.(disk.DirLister); ok {
			entries, err = listRecursive(dl, dirPath, entries, 0)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "Error listing files in %q: %v\n", diskPath, err)
		return 1
	}

	useColor := terminal.Detect(stdout).ANSI
	printFormat(stdout, reader.Format())

	header := reader.Header()
	if header != nil && (header.Name != "" || header.ID != "" || header.DOSType != "") {
		fmt.Fprintf(stdout, "%s\n", terminal.Colorize(useColor, terminal.BoldCyan, "Label:"))
		nameStr := formatLabel(header.Name)
		if header.ID != "" || header.DOSType != "" {
			if header.Name == "" {
				nameStr = `""`
			}
			fmt.Fprintf(stdout, "  %s %s,%s\n", nameStr, header.ID, header.DOSType)
		} else if header.Name != "" {
			fmt.Fprintf(stdout, "  %s\n", nameStr)
		}
		fmt.Fprintln(stdout)
	}

	var corruptWarnings []string
	seenWarnings := make(map[string]bool)

	if dirPath == "" {
		fmt.Fprintf(stdout, "%s\n", terminal.Colorize(useColor, terminal.BoldCyan, "Contents:"))
	} else {
		fmt.Fprintf(stdout, "%s\n", terminal.Colorize(useColor, terminal.BoldCyan, fmt.Sprintf("Contents of %s/:", formatLabel(dirPath))))
	}

	// Show an extra "Native" column when any entry has a platform specific
	// rendering of its name (e.g. Apple II inverse / flashing characters).
	displayNames := make([]string, len(entries))
	nameWidth := 0
	hasNative := false
	for i, entry := range entries {
		n := entry.Name
		if entry.IsDir {
			n += "/"
		}
		displayNames[i] = formatFilename(n)
		if w := utf8.RuneCountInString(displayNames[i]); w > nameWidth {
			nameWidth = w
		}
		if nativeDiffers(entry) {
			hasNative = true
		}
	}
	useANSI := hasNative && useColor
	var hdr string
	if hasNative {
		if nameWidth < len("Name") {
			nameWidth = len("Name")
		}
		hdr = fmt.Sprintf("  %-4s %-19s %8s %-*s %s", "Type", "Modified", "Size", nameWidth, "Name", "Native")
	} else {
		hdr = fmt.Sprintf("  %-4s %-19s %8s %s", "Type", "Modified", "Size", "Name")
	}
	fmt.Fprintf(stdout, "%s\n", terminal.Colorize(useColor, terminal.Dim, hdr))

	for i, entry := range entries {
		if entry.Corrupt && entry.Error != "" {
			// Record unique directory sector errors for the summary warning
			for _, part := range strings.Split(entry.Error, "; ") {
				if strings.HasPrefix(part, "track ") && !seenWarnings[part] {
					seenWarnings[part] = true
					corruptWarnings = append(corruptWarnings, part)
				}
			}
		}
		nameColor := ""
		if entry.Deleted {
			nameColor = terminal.DimRed
		} else if entry.Corrupt {
			nameColor = terminal.BoldRed
		} else if entry.IsDir {
			nameColor = terminal.BoldBlue
		}
		typeIndicator := "-"
		if entry.Deleted {
			typeIndicator = "del"
		} else if entry.Corrupt {
			typeIndicator = "?"
		} else if entry.IsDir {
			typeIndicator = "d"
		}
		displayName := displayNames[i]
		coloredName := displayName
		if nameColor != "" {
			coloredName = terminal.Colorize(useColor, nameColor, displayName)
		}
		typeCol := fmt.Sprintf("%-4s", typeIndicator)
		if nameColor != "" {
			typeCol = terminal.Colorize(useColor, nameColor, typeCol)
		}
		timeStr := "                   "
		if entry.ModTime != nil {
			timeStr = entry.ModTime.Format("2006-01-02 15:04:05")
			if entry.DateOnly {
				timeStr = entry.ModTime.Format("2006-01-02         ")
			}
		}
		timeCol := terminal.Colorize(useColor, terminal.Dim, timeStr)
		sizeCol := terminal.Colorize(useColor, terminal.Green, fmt.Sprintf("%8d", entry.Size))
		if hasNative {
			pad := strings.Repeat(" ", nameWidth-utf8.RuneCountInString(displayName))
			native := terminal.Render(entry.Native, useANSI)
			if len(entry.Native) == 0 {
				native = entry.Name
			}
			fmt.Fprintf(stdout, "  %s %s %s %s%s %s\n", typeCol, timeCol, sizeCol, coloredName, pad, native)
		} else {
			fmt.Fprintf(stdout, "  %s %s %s %s\n", typeCol, timeCol, sizeCol, coloredName)
		}
	}

	hasCorrupt := false
	for _, entry := range entries {
		if entry.Corrupt {
			hasCorrupt = true
			break
		}
	}
	if hasCorrupt {
		fmt.Fprintln(stdout)
		if len(corruptWarnings) > 0 {
			fmt.Fprintf(stdout, "%s\n", terminal.Colorize(useColor, terminal.BoldYellow, fmt.Sprintf("Warning: broken directory on disk (%s)", strings.Join(corruptWarnings, "; "))))
		} else {
			fmt.Fprintf(stdout, "%s\n", terminal.Colorize(useColor, terminal.BoldYellow, "Warning: broken directory on disk (corrupted directory entries)"))
		}
	}

	if wr, ok := reader.(disk.Warner); ok {
		if warnings := wr.Warnings(); len(warnings) > 0 {
			fmt.Fprintln(stdout)
			for _, w := range warnings {
				fmt.Fprintf(stdout, "%s\n", terminal.Colorize(useColor, terminal.BoldYellow, "Warning: "+w))
			}
		}
	}

	usage, err := reader.Usage()
	if err != nil {
		fmt.Fprintf(stderr, "Warning: unable to calculate disk usage: %v\n", err)
		return 0
	}

	if usage != nil && usage.HasUsage {
		inUsePct := (float64(usage.InUseSectors) / float64(usage.TotalSectors)) * 100.0
		freePct := (float64(usage.FreeSectors) / float64(usage.TotalSectors)) * 100.0

		descWidth := 7
		if len(usage.FormattedDesc) > descWidth {
			descWidth = len(usage.FormattedDesc)
		}
		if len(usage.UnformattedDesc) > descWidth {
			descWidth = len(usage.UnformattedDesc)
		}
		fmtStr := fmt.Sprintf("  %%-12s %%%ds (%%s bytes)\n", descWidth)

		fmt.Fprintln(stdout)
		fmt.Fprintf(stdout, "%s\n", terminal.Colorize(useColor, terminal.BoldCyan, "Capacity:"))
		fmt.Fprintf(stdout, fmtStr, "Formatted:", usage.FormattedDesc, formatWithCommas(usage.FormattedCapacity))
		if usage.UnformattedDesc != "" {
			fmt.Fprintf(stdout, fmtStr, "Unformatted:", usage.UnformattedDesc, formatWithCommas(usage.UnformattedCapacity))
		}
		fmt.Fprintln(stdout)
		fmt.Fprintf(stdout, "%s\n", terminal.Colorize(useColor, terminal.BoldCyan, "Usage:"))
		if usage.BAMSectors > 0 {
			bamPct := (float64(usage.BAMSectors) / float64(usage.TotalSectors)) * 100.0
			fmt.Fprintf(stdout, "  BAM:    %5.1f%% %6s sectors (%s bytes)\n",
				bamPct, formatWithCommas(usage.BAMSectors), formatWithCommas(usage.BAMBytes))
		}
		fmt.Fprintf(stdout, "  In-use: %5.1f%% %6s sectors (%s bytes)\n",
			inUsePct, formatWithCommas(usage.InUseSectors), formatWithCommas(usage.InUseBytes))
		fmt.Fprintf(stdout, "  Free:   %5.1f%% %6s sectors (%s bytes)\n",
			freePct, formatWithCommas(usage.FreeSectors), formatWithCommas(usage.FreeBytes))
		if usage.ExtraSectors > 0 {
			extraPct := (float64(usage.ExtraSectors) / float64(usage.TotalSectors)) * 100.0
			fmt.Fprintf(stdout, "  Extra:  %5.1f%% %6s sectors (%s bytes)\n",
				extraPct, formatWithCommas(usage.ExtraSectors), formatWithCommas(usage.ExtraBytes))
		}
		fmt.Fprintf(stdout, "  Total:  %5.1f%% %6s sectors (%s bytes)\n",
			100.0, formatWithCommas(usage.TotalSectors), formatWithCommas(usage.TotalBytes))
	}

	return 0
}

func runDump(diskPath string, args []string, stdout, stderr io.Writer) int {
	dumpFlags := flag.NewFlagSet("dump", flag.ContinueOnError)
	dumpFlags.SetOutput(stderr)
	dumpFlags.Usage = func() {
		printDumpHelp(stderr)
	}
	if err := dumpFlags.Parse(args); err != nil {
		return 1
	}
	if dumpFlags.NArg() != 0 {
		printDumpHelp(stderr)
		return 1
	}

	f, err := openHostFile(diskPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error opening file %q: %v\n", diskPath, err)
		return 1
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		fmt.Fprintf(stderr, "Error getting file info for %q: %v\n", diskPath, err)
		return 1
	}

	reader, err := disk.Open(diskPath, f, fi.Size())
	if err != nil {
		fmt.Fprintf(stderr, "Error inspecting %q: %v\n", diskPath, err)
		return 1
	}

	if err := reader.Dump(stdout); err != nil {
		fmt.Fprintf(stderr, "Error dumping %q: %v\n", diskPath, err)
		return 1
	}

	return 0
}

func runBoot(diskPath string, args []string, stdout, stderr io.Writer) int {
	bootFlags := flag.NewFlagSet("boot", flag.ContinueOnError)
	bootFlags.SetOutput(stderr)
	bootFlags.Usage = func() {
		printBootHelp(stderr)
	}
	disassembleFlag := bootFlags.Bool("d", false, "disassemble boot sector code")
	if err := bootFlags.Parse(args); err != nil {
		return 1
	}
	if bootFlags.NArg() != 0 {
		printBootHelp(stderr)
		return 1
	}

	f, err := openHostFile(diskPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error opening file %q: %v\n", diskPath, err)
		return 1
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		fmt.Fprintf(stderr, "Error getting file info for %q: %v\n", diskPath, err)
		return 1
	}

	reader, err := disk.Open(diskPath, f, fi.Size())
	if err != nil {
		fmt.Fprintf(stderr, "Error inspecting %q: %v\n", diskPath, err)
		return 1
	}

	bd, ok := reader.(disk.BootDumper)
	if !ok {
		fmt.Fprintf(stderr, "Error dumping boot sector of %q: boot sector dump is not supported for this disk format\n", diskPath)
		return 1
	}

	printFormat(stdout, reader.Format())
	if err := bd.DumpBoot(stdout, *disassembleFlag); err != nil {
		fmt.Fprintf(stderr, "Error dumping boot sector of %q: %v\n", diskPath, err)
		return 1
	}

	return 0
}

func runCat(diskPath string, args []string, stdout, stderr io.Writer) int {
	catFlags := flag.NewFlagSet("cat", flag.ContinueOnError)
	catFlags.SetOutput(stderr)
	catFlags.Usage = func() {
		printCatHelp(stderr)
	}
	if err := catFlags.Parse(args); err != nil {
		return 1
	}
	if catFlags.NArg() != 1 {
		printCatHelp(stderr)
		return 1
	}

	filePath := catFlags.Arg(0)

	f, err := openHostFile(diskPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error opening file %q: %v\n", diskPath, err)
		return 1
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		fmt.Fprintf(stderr, "Error getting file info for %q: %v\n", diskPath, err)
		return 1
	}

	reader, err := disk.Open(diskPath, f, fi.Size())
	if err != nil {
		fmt.Fprintf(stderr, "Error opening %q: %v\n", diskPath, err)
		return 1
	}

	content, err := reader.ReadFile(filePath)
	if err != nil {
		fmt.Fprintf(stderr, "Error reading %q in %q: %v\n", filePath, diskPath, err)
		return 1
	}

	if _, err := stdout.Write(content); err != nil {
		fmt.Fprintf(stderr, "Error writing content to stdout: %v\n", err)
		return 1
	}

	return 0
}

func openEmbedded(parent disk.Reader, name string, data []byte) (disk.Reader, error) {
	r := bytes.NewReader(data)
	size := int64(len(data))
	if inner, err := disk.Open(name, r, size); err == nil {
		return inner, nil
	}
	if bytes.HasPrefix(data, []byte("C64 CARTRIDGE")) {
		return disk.Open(name+".crt", r, size)
	}
	if f := parent.Format(); f != nil && f.Platform == "Commodore 64" && len(data) >= 2 {
		return disk.Open(name+".prg", r, size)
	}
	return nil, fmt.Errorf("unrecognized embedded file format for %q (%d bytes)", name, len(data))
}

func runEmbedded(diskPath, innerPath string, rest []string, stdout, stderr io.Writer) int {
	f, err := openHostFile(diskPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error opening disk image %q: %v\n", diskPath, err)
		return 1
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		fmt.Fprintf(stderr, "Error getting file info for %q: %v\n", diskPath, err)
		return 1
	}

	parent, err := disk.Open(diskPath, f, fi.Size())
	if err != nil {
		fmt.Fprintf(stderr, "Error reading disk image %q: %v\n", diskPath, err)
		return 1
	}

	// If no extra command was given and innerPath is a directory, list it.
	if len(rest) == 0 {
		if dl, ok := parent.(disk.DirLister); ok {
			if _, derr := dl.ListDir(strings.Trim(innerPath, `/\`)); derr == nil {
				return runLs(diskPath, innerPath, stdout, stderr)
			}
		}
	}

	data, err := parent.ReadFile(innerPath)
	if err != nil {
		// Fall back to runLs so directory errors are reported consistently.
		if len(rest) == 0 {
			return runLs(diskPath, innerPath, stdout, stderr)
		}
		fmt.Fprintf(stderr, "Error reading %q in %q: %v\n", innerPath, diskPath, err)
		return 1
	}

	inner, err := openEmbedded(parent, innerPath, data)
	if err != nil {
		fmt.Fprintf(stderr, "Error inspecting %q in %q: %v\n", innerPath, diskPath, err)
		return 1
	}

	if len(rest) == 0 {
		return lsReader(inner, innerPath, "", stdout, stderr)
	}
	switch rest[0] {
	case "dump":
		if err := inner.Dump(stdout); err != nil {
			fmt.Fprintf(stderr, "Error dumping %q: %v\n", innerPath, err)
			return 1
		}
		return 0
	case "boot":
		disasm := len(rest) > 1 && rest[1] == "-d"
		bd, ok := inner.(disk.BootDumper)
		if !ok {
			fmt.Fprintf(stderr, "Error dumping boot sector of %q: boot sector dump is not supported for this disk format\n", innerPath)
			return 1
		}
		printFormat(stdout, inner.Format())
		if err := bd.DumpBoot(stdout, disasm); err != nil {
			fmt.Fprintf(stderr, "Error dumping boot sector of %q: %v\n", innerPath, err)
			return 1
		}
		return 0
	case "cat":
		if len(rest) != 2 {
			printCatHelp(stderr)
			return 1
		}
		content, err := inner.ReadFile(rest[1])
		if err != nil {
			fmt.Fprintf(stderr, "Error reading %q in %q: %v\n", rest[1], innerPath, err)
			return 1
		}
		stdout.Write(content)
		return 0
	default:
		fmt.Fprintf(stderr, "Unknown command: %s\n\n", rest[0])
		printHelp(stderr)
		return 1
	}
}

func collectHostFiles(paths []string) ([]adf.FileToAdd, error) {
	var files []adf.FileToAdd
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("failed to stat %q: %w", p, err)
		}
		if fi.IsDir() {
			err = filepath.Walk(p, func(cur string, info os.FileInfo, werr error) error {
				if werr != nil {
					return werr
				}
				if info.IsDir() {
					return nil
				}
				data, err := os.ReadFile(cur)
				if err != nil {
					return err
				}
				rel := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(cur)), "./")
				files = append(files, adf.FileToAdd{
					Path:    rel,
					Data:    data,
					ModTime: info.ModTime(),
				})
				return nil
			})
			if err != nil {
				return nil, fmt.Errorf("failed reading directory %q: %w", p, err)
			}
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("failed reading %q: %w", p, err)
		}
		rel := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(p)), "./")
		files = append(files, adf.FileToAdd{
			Path:    rel,
			Data:    data,
			ModTime: fi.ModTime(),
		})
	}
	return files, nil
}

func runCreate(diskPath string, args []string, stdout, stderr io.Writer) int {
	createFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	createFlags.SetOutput(stderr)
	createFlags.Usage = func() {
		printCreateHelp(stderr)
	}
	if err := createFlags.Parse(args); err != nil {
		return 1
	}

	ext := strings.ToLower(filepath.Ext(diskPath))
	posArgs := createFlags.Args()

	// Disambiguate extensions shared across multiple platforms/filesystems.
	format := ""
	switch ext {
	case ".img", ".ima", ".vfd":
		if len(posArgs) == 0 || strings.ToLower(posArgs[0]) != "ibm" {
			fmt.Fprintf(stderr, "Error creating %q: ambiguous extension %q; specify format first (e.g. rdt %s create ibm [<path> ...]; supported: ibm)\n",
				diskPath, ext, filepath.Base(diskPath))
			return 1
		}
		format = "ibm"
		posArgs = posArgs[1:]
	case ".dsk":
		if len(posArgs) == 0 || (strings.ToLower(posArgs[0]) != "dos33" && strings.ToLower(posArgs[0]) != "apple2") {
			fmt.Fprintf(stderr, "Error creating %q: ambiguous extension %q; specify format first (e.g. rdt %s create dos33 [<path> ...]; supported: dos33, apple2)\n",
				diskPath, ext, filepath.Base(diskPath))
			return 1
		}
		format = "dos33"
		posArgs = posArgs[1:]
	}

	files, err := collectHostFiles(posArgs)
	if err != nil {
		fmt.Fprintf(stderr, "Error reading input files: %v\n", err)
		return 1
	}

	base := filepath.Base(diskPath)
	volName := strings.TrimSuffix(base, filepath.Ext(base))

	var out []byte
	switch ext {
	case ".adf":
		fs := adf.Create(volName, false)
		if err := fs.AddFiles(files); err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
		out = fs.Bytes()
	case ".lha", ".lzh":
		arc := lha.Create()
		lf := make([]lha.FileToAdd, len(files))
		for i, f := range files {
			lf[i] = lha.FileToAdd{Path: f.Path, Data: f.Data, ModTime: f.ModTime}
		}
		if err := arc.AddFiles(lf); err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
		out = arc.Bytes()
	case ".d64":
		cf := make([]c64.FileToAdd, len(files))
		for i, f := range files {
			cf[i] = c64.FileToAdd{Name: f.Path, Data: f.Data}
		}
		out, err = c64.AddFilesD64(c64.CreateD64(volName, "01"), cf)
		if err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
	case ".t64":
		cf := make([]c64.FileToAdd, len(files))
		for i, f := range files {
			cf[i] = c64.FileToAdd{Name: f.Path, Data: f.Data}
		}
		out = c64.CreateT64(volName, cf)
	case ".img", ".ima", ".vfd":
		_ = format
		imf := make([]ibm.FileToAdd, len(files))
		for i, f := range files {
			imf[i] = ibm.FileToAdd{Path: f.Path, Data: f.Data, ModTime: f.ModTime}
		}
		out, err = ibm.AddFilesFAT12(ibm.CreateFAT12(volName), imf)
		if err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
	case ".dsk", ".do":
		_ = format
		af := make([]apple2.FileToAdd, len(files))
		for i, f := range files {
			af[i] = apple2.FileToAdd{Name: f.Path, Data: f.Data}
		}
		out, err = apple2.AddFilesDOS33(apple2.CreateDOS33(254), af)
		if err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
	case ".atr":
		atf := make([]atari.FileToAdd, len(files))
		for i, f := range files {
			atf[i] = atari.FileToAdd{Name: f.Path, Data: f.Data}
		}
		out, err = atari.AddFilesATR(atari.CreateATR(), atf)
		if err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
	default:
		fmt.Fprintf(stderr, "Error creating %q: create is not supported for %s images\n", diskPath, ext)
		return 1
	}

	if err := os.WriteFile(diskPath, out, 0644); err != nil {
		fmt.Fprintf(stderr, "Error writing %q: %v\n", diskPath, err)
		return 1
	}
	return 0
}

func openADF(diskPath string) (*adf.FileSystem, error) {
	f, err := openHostFile(diskPath)
	if err != nil {
		return nil, fmt.Errorf("opening disk image %q: %w", diskPath, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("getting file info for %q: %w", diskPath, err)
	}
	fs, err := adf.Open(f, fi.Size())
	if err != nil {
		return nil, fmt.Errorf("reading disk image %q: %w", diskPath, err)
	}
	return fs, nil
}

func runAdd(diskPath string, args []string, stdout, stderr io.Writer) int {
	addFlags := flag.NewFlagSet("add", flag.ContinueOnError)
	addFlags.SetOutput(stderr)
	addFlags.Usage = func() {
		printAddHelp(stderr)
	}
	if err := addFlags.Parse(args); err != nil {
		return 1
	}
	if addFlags.NArg() == 0 {
		printAddHelp(stderr)
		return 1
	}

	files, err := collectHostFiles(addFlags.Args())
	if err != nil {
		fmt.Fprintf(stderr, "Error reading input files: %v\n", err)
		return 1
	}

	ext := strings.ToLower(filepath.Ext(diskPath))
	var out []byte
	switch ext {
	case ".adf":
		fs, err := openADF(diskPath)
		if err != nil {
			fmt.Fprintf(stderr, "Error %v\n", err)
			return 1
		}
		if err := fs.AddFiles(files); err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
		out = fs.Bytes()
	case ".lha", ".lzh":
		raw, err := os.ReadFile(diskPath)
		if err != nil {
			fmt.Fprintf(stderr, "Error opening %q: %v\n", diskPath, err)
			return 1
		}
		arc, err := lha.Open(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			fmt.Fprintf(stderr, "Error reading %q: %v\n", diskPath, err)
			return 1
		}
		lf := make([]lha.FileToAdd, len(files))
		for i, f := range files {
			lf[i] = lha.FileToAdd{Path: f.Path, Data: f.Data, ModTime: f.ModTime}
		}
		if err := arc.AddFiles(lf); err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
		out = arc.Bytes()
	case ".d64":
		raw, err := os.ReadFile(diskPath)
		if err != nil {
			fmt.Fprintf(stderr, "Error opening %q: %v\n", diskPath, err)
			return 1
		}
		cf := make([]c64.FileToAdd, len(files))
		for i, f := range files {
			cf[i] = c64.FileToAdd{Name: f.Path, Data: f.Data}
		}
		out, err = c64.AddFilesD64(raw, cf)
		if err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
	case ".t64":
		raw, err := os.ReadFile(diskPath)
		if err != nil {
			fmt.Fprintf(stderr, "Error opening %q: %v\n", diskPath, err)
			return 1
		}
		cf := make([]c64.FileToAdd, len(files))
		for i, f := range files {
			cf[i] = c64.FileToAdd{Name: f.Path, Data: f.Data}
		}
		out, err = c64.AddFilesT64(raw, cf)
		if err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
	case ".img", ".ima", ".vfd":
		raw, err := os.ReadFile(diskPath)
		if err != nil {
			fmt.Fprintf(stderr, "Error opening %q: %v\n", diskPath, err)
			return 1
		}
		imf := make([]ibm.FileToAdd, len(files))
		for i, f := range files {
			imf[i] = ibm.FileToAdd{Path: f.Path, Data: f.Data, ModTime: f.ModTime}
		}
		out, err = ibm.AddFilesFAT12(raw, imf)
		if err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
	case ".dsk", ".do":
		raw, err := os.ReadFile(diskPath)
		if err != nil {
			fmt.Fprintf(stderr, "Error opening %q: %v\n", diskPath, err)
			return 1
		}
		af := make([]apple2.FileToAdd, len(files))
		for i, f := range files {
			af[i] = apple2.FileToAdd{Name: f.Path, Data: f.Data}
		}
		out, err = apple2.AddFilesDOS33(raw, af)
		if err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
	case ".atr":
		raw, err := os.ReadFile(diskPath)
		if err != nil {
			fmt.Fprintf(stderr, "Error opening %q: %v\n", diskPath, err)
			return 1
		}
		atf := make([]atari.FileToAdd, len(files))
		for i, f := range files {
			atf[i] = atari.FileToAdd{Name: f.Path, Data: f.Data}
		}
		out, err = atari.AddFilesATR(raw, atf)
		if err != nil {
			fmt.Fprintf(stderr, "Error adding files to %q: %v\n", diskPath, err)
			return 1
		}
	default:
		fmt.Fprintf(stderr, "Error modifying %q: add is not supported for %s images\n", diskPath, ext)
		return 1
	}

	if err := os.WriteFile(diskPath, out, 0644); err != nil {
		fmt.Fprintf(stderr, "Error writing %q: %v\n", diskPath, err)
		return 1
	}
	return 0
}

func runRm(diskPath string, args []string, stdout, stderr io.Writer) int {
	rmFlags := flag.NewFlagSet("rm", flag.ContinueOnError)
	rmFlags.SetOutput(stderr)
	rmFlags.Usage = func() {
		printRmHelp(stderr)
	}
	if err := rmFlags.Parse(args); err != nil {
		return 1
	}
	if rmFlags.NArg() == 0 {
		printRmHelp(stderr)
		return 1
	}

	if strings.ToLower(filepath.Ext(diskPath)) != ".adf" {
		fmt.Fprintf(stderr, "Error modifying %q: rm is currently only supported for .adf images\n", diskPath)
		return 1
	}

	fs, err := openADF(diskPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error %v\n", err)
		return 1
	}

	removed, err := fs.RemoveFiles(rmFlags.Args())
	if err != nil {
		fmt.Fprintf(stderr, "Error removing files from %q: %v\n", diskPath, err)
		return 1
	}

	if err := os.WriteFile(diskPath, fs.Bytes(), 0644); err != nil {
		fmt.Fprintf(stderr, "Error writing %q: %v\n", diskPath, err)
		return 1
	}
	for _, p := range removed {
		fmt.Fprintln(stdout, p)
	}
	return 0
}

func runMv(diskPath string, args []string, stdout, stderr io.Writer) int {
	mvFlags := flag.NewFlagSet("mv", flag.ContinueOnError)
	mvFlags.SetOutput(stderr)
	mvFlags.Usage = func() {
		printMvHelp(stderr)
	}
	if err := mvFlags.Parse(args); err != nil {
		return 1
	}
	if mvFlags.NArg() != 2 {
		printMvHelp(stderr)
		return 1
	}

	if strings.ToLower(filepath.Ext(diskPath)) != ".adf" {
		fmt.Fprintf(stderr, "Error modifying %q: mv is currently only supported for .adf images\n", diskPath)
		return 1
	}

	fs, err := openADF(diskPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error %v\n", err)
		return 1
	}

	if err := fs.Rename(mvFlags.Arg(0), mvFlags.Arg(1)); err != nil {
		fmt.Fprintf(stderr, "Error renaming in %q: %v\n", diskPath, err)
		return 1
	}

	if err := os.WriteFile(diskPath, fs.Bytes(), 0644); err != nil {
		fmt.Fprintf(stderr, "Error writing %q: %v\n", diskPath, err)
		return 1
	}
	return 0
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printHelp(stderr)
		return 1
	}

	switch args[0] {
	case "-v", "--version":
		fmt.Fprintf(stdout, "rdt version %s\n", version)
		return 0
	case "-h", "--help":
		printHelp(stdout)
		return 0
	case "terminal":
		terminal.Print(stdout, terminal.Detect(stdout))
		return 0
	}

	if strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(stderr, "Unknown option: %s\n\n", args[0])
		printHelp(stderr)
		return 1
	}

	diskPath := args[0]
	rest := args[1:]
	if len(rest) == 0 {
		return runLs(diskPath, "", stdout, stderr)
	}

	switch rest[0] {
	case "dump":
		return runDump(diskPath, rest[1:], stdout, stderr)
	case "boot":
		return runBoot(diskPath, rest[1:], stdout, stderr)
	case "cat":
		return runCat(diskPath, rest[1:], stdout, stderr)
	case "create":
		return runCreate(diskPath, rest[1:], stdout, stderr)
	case "add":
		return runAdd(diskPath, rest[1:], stdout, stderr)
	case "rm":
		return runRm(diskPath, rest[1:], stdout, stderr)
	case "mv":
		return runMv(diskPath, rest[1:], stdout, stderr)
	default:
		if !strings.HasPrefix(rest[0], "-") {
			return runEmbedded(diskPath, rest[0], rest[1:], stdout, stderr)
		}
		fmt.Fprintf(stderr, "Unknown command: %s\n\n", rest[0])
		printHelp(stderr)
		return 1
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
