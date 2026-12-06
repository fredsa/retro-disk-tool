package adf

import (
	"encoding/binary"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
)

// FileToAdd describes a file to write into an ADF image.
type FileToAdd struct {
	Path    string    // slash-separated relative path inside the disk (e.g. "bar" or "boo/baz")
	Data    []byte    // file contents
	ModTime time.Time // modification timestamp (defaults to time.Now() if zero)
}

func putU32(b []byte, off int, v uint32) {
	binary.BigEndian.PutUint32(b[off:], v)
}

// updateBlockChecksum sets the standard AmigaDOS block checksum at offset 20.
func updateBlockChecksum(blk []byte) {
	putU32(blk, 20, 0)
	var sum uint32
	for i := 0; i < SectorSize; i += 4 {
		sum += binary.BigEndian.Uint32(blk[i:])
	}
	putU32(blk, 20, -sum)
}

// updateBitmapChecksum sets the bitmap block checksum at offset 0.
func updateBitmapChecksum(blk []byte) {
	putU32(blk, 0, 0)
	var sum uint32
	for i := 4; i < SectorSize; i += 4 {
		sum += binary.BigEndian.Uint32(blk[i:])
	}
	putU32(blk, 0, -sum)
}

// updateBootChecksum sets the Amiga bootblock checksum at offset 4 (over blocks 0 and 1).
func updateBootChecksum(data []byte) {
	putU32(data, 4, 0)
	var sum uint32
	for i := 0; i < 2*SectorSize; i += 4 {
		prev := sum
		sum += binary.BigEndian.Uint32(data[i:])
		if sum < prev {
			sum++ // 1's complement carry wrap
		}
	}
	putU32(data, 4, ^sum)
}

func encodeAmigaDate(t time.Time) (days, mins, ticks uint32) {
	if t.IsZero() {
		t = time.Now().UTC()
	}
	t = t.UTC()
	if t.Before(amigaEpoch) {
		return 0, 0, 0
	}
	d := t.Sub(amigaEpoch)
	totalDays := int64(d / (24 * time.Hour))
	rem := d - time.Duration(totalDays)*24*time.Hour
	totalMins := int64(rem / time.Minute)
	rem -= time.Duration(totalMins) * time.Minute
	totalTicks := int64(rem / (time.Second / 50))
	return uint32(totalDays), uint32(totalMins), uint32(totalTicks)
}

func setAmigaTimestamp(blk []byte, off int, t time.Time) {
	days, mins, ticks := encodeAmigaDate(t)
	putU32(blk, off, days)
	putU32(blk, off+4, mins)
	putU32(blk, off+8, ticks)
}

func setAmigaName(blk []byte, name string) {
	if len(name) > 30 {
		name = name[:30]
	}
	blk[432] = byte(len(name))
	copy(blk[433:463], make([]byte, 30))
	copy(blk[433:], name)
}

// amigaHash computes the AmigaDOS case-insensitive hash table index (0..71).
func amigaHash(name string) uint32 {
	h := uint32(len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		h = (h*13 + uint32(c)) & 0x7FF
	}
	return h % tableEntries
}

// Create creates a new blank DD (880 KiB) ADF filesystem.
func Create(volumeName string, ffs bool) *FileSystem {
	if volumeName == "" {
		volumeName = "Empty"
	}
	if len(volumeName) > 30 {
		volumeName = volumeName[:30]
	}
	data := make([]byte, DiskSize)
	copy(data[0:4], "DOS\x00")
	if ffs {
		data[3] = 1
	}
	putU32(data, 8, RootSector)
	updateBootChecksum(data)

	fs := &FileSystem{data: data, sectors: TotalSectors}
	now := time.Now().UTC()

	const bmSector = RootSector + 1 // 881
	root := fs.block(RootSector)
	putU32(root, 0, TypeHeader)
	putU32(root, 12, tableEntries)
	putU32(root, 312, 0xFFFFFFFF) // bitmap valid
	putU32(root, 316, bmSector)
	setAmigaTimestamp(root, 420, now) // last root alteration
	setAmigaName(root, volumeName)
	setAmigaTimestamp(root, 472, now) // last disk alteration
	setAmigaTimestamp(root, 484, now) // filesystem creation
	putU32(root, 508, uint32(SecTypeRoot))
	updateBlockChecksum(root)

	bm := fs.block(bmSector)
	for blk := 2; blk < TotalSectors; blk++ {
		if blk == RootSector || blk == bmSector {
			continue
		}
		word := 4 + (blk-2)/32*4
		putU32(bm, word, u32(bm, word)|(1<<uint((blk-2)%32)))
	}
	updateBitmapChecksum(bm)
	return fs
}

// Bytes returns the raw ADF image bytes.
func (fs *FileSystem) Bytes() []byte {
	return fs.data
}

func (fs *FileSystem) bitmapPages() []uint32 {
	root := fs.block(fs.rootBlock())
	var pages []uint32
	for i := 0; i < 25; i++ {
		p := u32(root, 316+i*4)
		if p == 0 {
			break
		}
		pages = append(pages, p)
	}
	return pages
}

func (fs *FileSystem) isBlockFree(n uint32) bool {
	if n < 2 || int(n) >= fs.sectors {
		return false
	}
	pages := fs.bitmapPages()
	idx := int(n - 2)
	pageIdx := idx / (127 * 32)
	if pageIdx >= len(pages) {
		return false
	}
	bm := fs.block(pages[pageIdx])
	if bm == nil {
		return false
	}
	bitInPage := idx % (127 * 32)
	word := 4 + (bitInPage/32)*4
	return (u32(bm, word) & (1 << uint(bitInPage%32))) != 0
}

func (fs *FileSystem) setBlockUsed(n uint32) {
	pages := fs.bitmapPages()
	idx := int(n - 2)
	pageIdx := idx / (127 * 32)
	if pageIdx >= len(pages) {
		return
	}
	bm := fs.block(pages[pageIdx])
	if bm == nil {
		return
	}
	bitInPage := idx % (127 * 32)
	word := 4 + (bitInPage/32)*4
	putU32(bm, word, u32(bm, word)&^(1<<uint(bitInPage%32)))
	updateBitmapChecksum(bm)
}

func (fs *FileSystem) setBlockFree(n uint32) {
	if n < 2 || int(n) >= fs.sectors {
		return
	}
	pages := fs.bitmapPages()
	idx := int(n - 2)
	pageIdx := idx / (127 * 32)
	if pageIdx >= len(pages) {
		return
	}
	bm := fs.block(pages[pageIdx])
	if bm == nil {
		return
	}
	bitInPage := idx % (127 * 32)
	word := 4 + (bitInPage/32)*4
	putU32(bm, word, u32(bm, word)|(1<<uint(bitInPage%32)))
	updateBitmapChecksum(bm)
}

func (fs *FileSystem) freeBlockCount() int {
	count := 0
	for n := uint32(2); int(n) < fs.sectors; n++ {
		if fs.isBlockFree(n) {
			count++
		}
	}
	return count
}

func (fs *FileSystem) allocBlock() (uint32, error) {
	start := fs.rootBlock() + 2
	for i := 0; i < fs.sectors-2; i++ {
		n := uint32(2 + (int(start)-2+i)%(fs.sectors-2))
		if fs.isBlockFree(n) {
			fs.setBlockUsed(n)
			blk := fs.block(n)
			for j := range blk {
				blk[j] = 0
			}
			return n, nil
		}
	}
	return 0, fmt.Errorf("no free blocks on ADF disk")
}

func (fs *FileSystem) findChild(dir uint32, name string) (uint32, bool, error) {
	entries, err := fs.readDir(dir)
	if err != nil {
		return 0, false, err
	}
	for _, e := range entries {
		if strings.EqualFold(e.Name, name) {
			return e.header, e.IsDir, nil
		}
	}
	return 0, false, nil
}

func (fs *FileSystem) linkEntry(dir, header uint32, name string) {
	dirBlk := fs.block(dir)
	slot := 24 + int(amigaHash(name))*4
	if first := u32(dirBlk, slot); first != 0 {
		putU32(fs.block(header), 496, first)
	}
	putU32(dirBlk, slot, header)
	setAmigaTimestamp(dirBlk, 420, time.Now().UTC())
	updateBlockChecksum(dirBlk)
}

func (fs *FileSystem) createDir(parent uint32, name string) (uint32, error) {
	n, err := fs.allocBlock()
	if err != nil {
		return 0, err
	}
	blk := fs.block(n)
	putU32(blk, 0, TypeHeader)
	putU32(blk, 4, n)
	setAmigaTimestamp(blk, 420, time.Now().UTC())
	setAmigaName(blk, name)
	putU32(blk, 500, parent)
	putU32(blk, 508, uint32(SecTypeDir))
	fs.linkEntry(parent, n, name)
	updateBlockChecksum(blk)
	return n, nil
}

func (fs *FileSystem) blocksForFile(size int) int {
	chunk := 488
	if fs.isFFS() {
		chunk = 512
	}
	dataBlocks := (size + chunk - 1) / chunk
	extBlocks := 0
	if dataBlocks > tableEntries {
		extBlocks = (dataBlocks - tableEntries + tableEntries - 1) / tableEntries
	}
	return 1 + dataBlocks + extBlocks
}

func cleanADFPath(p string) ([]string, error) {
	p = strings.ReplaceAll(p, "\\", "/")
	p = path.Clean("/" + p)
	p = strings.TrimPrefix(p, "/")
	if p == "" || p == "." {
		return nil, fmt.Errorf("empty file path")
	}
	parts := strings.Split(p, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, fmt.Errorf("invalid path component %q", part)
		}
		if len(part) > 30 {
			return nil, fmt.Errorf("filename %q exceeds 30-character AmigaDOS limit", part)
		}
	}
	return parts, nil
}

// AddFiles adds all files atomically to the ADF image, creating any needed
// parent subdirectories. If there is not enough free space or any path is
// invalid/conflicting, it returns an error without modifying the image.
func (fs *FileSystem) AddFiles(files []FileToAdd) error {
	if len(files) == 0 {
		return nil
	}

	type parsedFile struct {
		parts   []string
		data    []byte
		modTime time.Time
	}
	parsed := make([]parsedFile, 0, len(files))
	seenFiles := make(map[string]bool)
	plannedDirs := make(map[string]bool)
	totalBlocks := 0

	for _, f := range files {
		parts, err := cleanADFPath(f.Path)
		if err != nil {
			return fmt.Errorf("invalid path %q: %w", f.Path, err)
		}
		normKey := strings.ToLower(strings.Join(parts, "/"))
		if seenFiles[normKey] {
			return fmt.Errorf("duplicate file path %q", f.Path)
		}
		seenFiles[normKey] = true

		// Walk existing directories to count newly required parent dirs and check conflicts.
		curDir := fs.rootBlock()
		existsOnDisk := true
		for i := 0; i < len(parts)-1; i++ {
			dirKey := strings.ToLower(strings.Join(parts[:i+1], "/"))
			if existsOnDisk {
				child, isDir, err := fs.findChild(curDir, parts[i])
				if err != nil {
					return err
				}
				if child != 0 {
					if !isDir {
						return fmt.Errorf("cannot create directory %q: a file with that name already exists", strings.Join(parts[:i+1], "/"))
					}
					curDir = child
					continue
				}
				existsOnDisk = false
			}
			if !plannedDirs[dirKey] {
				plannedDirs[dirKey] = true
				totalBlocks++ // 1 block per new directory header
			}
		}

		// Check if target file already exists on disk.
		if existsOnDisk {
			child, _, err := fs.findChild(curDir, parts[len(parts)-1])
			if err != nil {
				return err
			}
			if child != 0 {
				return fmt.Errorf("path %q already exists on disk", strings.Join(parts, "/"))
			}
		}

		totalBlocks += fs.blocksForFile(len(f.Data))
		parsed = append(parsed, parsedFile{parts: parts, data: f.Data, modTime: f.ModTime})
	}

	free := fs.freeBlockCount()
	if totalBlocks > free {
		return fmt.Errorf("not enough space on ADF disk: need %d blocks (%d bytes), only %d blocks (%d bytes) free",
			totalBlocks, totalBlocks*SectorSize, free, free*SectorSize)
	}

	// Pre-flight passed; write directories and files.
	for _, pf := range parsed {
		curDir := fs.rootBlock()
		for i := 0; i < len(pf.parts)-1; i++ {
			child, _, err := fs.findChild(curDir, pf.parts[i])
			if err != nil {
				return err
			}
			if child == 0 {
				child, err = fs.createDir(curDir, pf.parts[i])
				if err != nil {
					return err
				}
			}
			curDir = child
		}
		if err := fs.writeFile(curDir, pf.parts[len(pf.parts)-1], pf.data, pf.modTime); err != nil {
			return err
		}
	}

	root := fs.block(fs.rootBlock())
	setAmigaTimestamp(root, 472, time.Now().UTC())
	updateBlockChecksum(root)
	return nil
}

func (fs *FileSystem) writeFile(parent uint32, name string, content []byte, modTime time.Time) error {
	h, err := fs.allocBlock()
	if err != nil {
		return err
	}
	hBlk := fs.block(h)
	putU32(hBlk, 0, TypeHeader)
	putU32(hBlk, 4, h)
	putU32(hBlk, 324, uint32(len(content)))
	setAmigaTimestamp(hBlk, 420, modTime)
	setAmigaName(hBlk, name)
	putU32(hBlk, 500, parent)
	secFile := int32(SecTypeFile)
	putU32(hBlk, 508, uint32(secFile))

	chunk := 488
	if fs.isFFS() {
		chunk = 512
	}
	var dataBlocks []uint32
	for off := 0; off < len(content); off += chunk {
		n, err := fs.allocBlock()
		if err != nil {
			return err
		}
		dataBlocks = append(dataBlocks, n)
	}
	for i, n := range dataBlocks {
		end := (i + 1) * chunk
		if end > len(content) {
			end = len(content)
		}
		part := content[i*chunk : end]
		blk := fs.block(n)
		if fs.isFFS() {
			copy(blk, part)
			continue
		}
		putU32(blk, 0, TypeData)
		putU32(blk, 4, h)
		putU32(blk, 8, uint32(i+1))
		putU32(blk, 12, uint32(len(part)))
		if i+1 < len(dataBlocks) {
			putU32(blk, 16, dataBlocks[i+1])
		}
		copy(blk[24:], part)
		updateBlockChecksum(blk)
	}
	if len(dataBlocks) > 0 {
		putU32(hBlk, 16, dataBlocks[0])
	}

	table := h
	for i := 0; i < len(dataBlocks); i += tableEntries {
		if i > 0 {
			ext, err := fs.allocBlock()
			if err != nil {
				return err
			}
			extBlk := fs.block(ext)
			putU32(extBlk, 0, TypeList)
			putU32(extBlk, 4, ext)
			putU32(extBlk, 500, h)
			putU32(extBlk, 508, uint32(secFile))
			putU32(fs.block(table), 504, ext)
			if table != h {
				updateBlockChecksum(fs.block(table))
			}
			table = ext
		}
		end := i + tableEntries
		if end > len(dataBlocks) {
			end = len(dataBlocks)
		}
		group := dataBlocks[i:end]
		putU32(fs.block(table), 8, uint32(len(group)))
		for j, n := range group {
			putU32(fs.block(table), 24+(tableEntries-1-j)*4, n)
		}
		if table != h {
			updateBlockChecksum(fs.block(table))
		}
	}

	fs.linkEntry(parent, h, name)
	updateBlockChecksum(hBlk)
	return nil
}

func (fs *FileSystem) unlinkEntry(dir, target uint32, name string) error {
	dirBlk := fs.block(dir)
	slot := 24 + int(amigaHash(name))*4
	cur := u32(dirBlk, slot)
	if cur == target {
		next := u32(fs.block(target), 496)
		putU32(dirBlk, slot, next)
		setAmigaTimestamp(dirBlk, 420, time.Now().UTC())
		updateBlockChecksum(dirBlk)
		return nil
	}
	visited := make(map[uint32]bool)
	for cur != 0 && !visited[cur] {
		visited[cur] = true
		curBlk := fs.block(cur)
		if curBlk == nil {
			break
		}
		next := u32(curBlk, 496)
		if next == target {
			putU32(curBlk, 496, u32(fs.block(target), 496))
			updateBlockChecksum(curBlk)
			setAmigaTimestamp(dirBlk, 420, time.Now().UTC())
			updateBlockChecksum(dirBlk)
			return nil
		}
		cur = next
	}
	return fmt.Errorf("entry %q (block %d) not found in directory %d hash chain", name, target, dir)
}

func (fs *FileSystem) freeFileBlocks(header uint32) {
	table := header
	visited := make(map[uint32]bool)
	for table != 0 && !visited[table] {
		visited[table] = true
		blk := fs.block(table)
		if blk == nil {
			break
		}
		highSeq := int(u32(blk, 8))
		if highSeq > tableEntries {
			highSeq = tableEntries
		}
		for j := 0; j < highSeq; j++ {
			if db := u32(blk, 24+(tableEntries-1-j)*4); db != 0 {
				fs.setBlockFree(db)
			}
		}
		nextExt := u32(blk, 504)
		fs.setBlockFree(table)
		table = nextExt
	}
}

func (fs *FileSystem) removeTree(parent, header uint32, name string, isDir bool) error {
	if isDir {
		children, err := fs.readDir(header)
		if err != nil {
			return err
		}
		for _, ch := range children {
			if err := fs.removeTree(header, ch.header, ch.Name, ch.IsDir); err != nil {
				return err
			}
		}
	}
	if err := fs.unlinkEntry(parent, header, name); err != nil {
		return err
	}
	if isDir {
		fs.setBlockFree(header)
	} else {
		fs.freeFileBlocks(header)
	}
	return nil
}

func (fs *FileSystem) collectAllPaths(dir uint32, prefix string, depth int) ([]string, error) {
	if depth > 32 {
		return nil, fmt.Errorf("directory nesting too deep")
	}
	entries, err := fs.readDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		p := e.Name
		if prefix != "" {
			p = prefix + "/" + e.Name
		}
		out = append(out, p)
		if e.IsDir {
			sub, err := fs.collectAllPaths(e.header, p, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		}
	}
	return out, nil
}

// RemoveFiles removes all files or directories matching any of the given RE2
// regular expression patterns (anchored to the full relative path), returning
// the list of removed paths. If any pattern is invalid or matches no entries,
// it returns an error without modifying the image.
func (fs *FileSystem) RemoveFiles(patterns []string) ([]string, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	allPaths, err := fs.collectAllPaths(fs.rootBlock(), "", 0)
	if err != nil {
		return nil, err
	}

	var matched [][]string
	seen := make(map[string]bool)
	for _, pat := range patterns {
		re, err := regexp.Compile("^(?:" + pat + ")$")
		if err != nil {
			return nil, fmt.Errorf("invalid regex %q: %w", pat, err)
		}
		hits := 0
		for _, p := range allPaths {
			if re.MatchString(p) {
				hits++
				if !seen[p] {
					seen[p] = true
					matched = append(matched, strings.Split(p, "/"))
				}
			}
		}
		if hits == 0 {
			return nil, fmt.Errorf("no files matching %q", pat)
		}
	}

	// Remove each matched path (re-resolving in case an earlier path already removed a parent dir).
	var removed []string
	for _, parts := range matched {
		curDir := fs.rootBlock()
		found := true
		for i := 0; i < len(parts)-1; i++ {
			child, isDir, err := fs.findChild(curDir, parts[i])
			if err != nil {
				return nil, err
			}
			if child == 0 || !isDir {
				found = false
				break
			}
			curDir = child
		}
		if !found {
			continue
		}
		name := parts[len(parts)-1]
		child, isDir, err := fs.findChild(curDir, name)
		if err != nil {
			return nil, err
		}
		if child == 0 {
			continue
		}
		if err := fs.removeTree(curDir, child, name, isDir); err != nil {
			return nil, err
		}
		p := strings.Join(parts, "/")
		if isDir {
			p += "/"
		}
		removed = append(removed, p)
	}

	root := fs.block(fs.rootBlock())
	setAmigaTimestamp(root, 472, time.Now().UTC())
	updateBlockChecksum(root)
	return removed, nil
}

// Rename moves or renames a file or directory from srcPath to dstPath.
// If dstPath is an existing directory, srcPath is moved into it keeping its name.
func (fs *FileSystem) Rename(srcPath, dstPath string) error {
	srcParts, err := cleanADFPath(srcPath)
	if err != nil {
		return fmt.Errorf("invalid source path %q: %w", srcPath, err)
	}
	dstParts, err := cleanADFPath(dstPath)
	if err != nil {
		return fmt.Errorf("invalid destination path %q: %w", dstPath, err)
	}

	// Resolve source parent and entry.
	srcParent := fs.rootBlock()
	for i := 0; i < len(srcParts)-1; i++ {
		child, isDir, err := fs.findChild(srcParent, srcParts[i])
		if err != nil {
			return err
		}
		if child == 0 || !isDir {
			return fmt.Errorf("source path %q not found", srcPath)
		}
		srcParent = child
	}
	srcName := srcParts[len(srcParts)-1]
	srcHeader, srcIsDir, err := fs.findChild(srcParent, srcName)
	if err != nil {
		return err
	}
	if srcHeader == 0 {
		return fmt.Errorf("source path %q not found", srcPath)
	}

	// Resolve destination parent and target name.
	dstParent := fs.rootBlock()
	for i := 0; i < len(dstParts)-1; i++ {
		child, isDir, err := fs.findChild(dstParent, dstParts[i])
		if err != nil {
			return err
		}
		if child == 0 || !isDir {
			return fmt.Errorf("destination directory %q not found", strings.Join(dstParts[:i+1], "/"))
		}
		if srcIsDir && child == srcHeader {
			return fmt.Errorf("cannot move directory %q into itself", srcPath)
		}
		dstParent = child
	}
	dstName := dstParts[len(dstParts)-1]
	existing, existingIsDir, err := fs.findChild(dstParent, dstName)
	if err != nil {
		return err
	}
	if existing != 0 {
		if existing == srcHeader && dstName == srcName {
			return nil // no-op
		}
		if existingIsDir {
			if srcIsDir && existing == srcHeader {
				return fmt.Errorf("cannot move directory %q into itself", srcPath)
			}
			dstParent = existing
			dstName = srcName
			if dup, _, err := fs.findChild(dstParent, dstName); err != nil {
				return err
			} else if dup != 0 {
				return fmt.Errorf("destination %q already exists", dstPath+"/"+dstName)
			}
		} else if existing != srcHeader {
			return fmt.Errorf("destination %q already exists", dstPath)
		}
	}

	// Unlink from source parent, update header, and link into destination parent.
	if err := fs.unlinkEntry(srcParent, srcHeader, srcName); err != nil {
		return err
	}
	blk := fs.block(srcHeader)
	putU32(blk, 496, 0) // clear old hash chain pointer before re-linking
	setAmigaName(blk, dstName)
	putU32(blk, 500, dstParent)
	setAmigaTimestamp(blk, 420, time.Now().UTC())
	fs.linkEntry(dstParent, srcHeader, dstName)
	updateBlockChecksum(blk)

	root := fs.block(fs.rootBlock())
	setAmigaTimestamp(root, 472, time.Now().UTC())
	updateBlockChecksum(root)
	return nil
}


