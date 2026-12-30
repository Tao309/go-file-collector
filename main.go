package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

type FileCollector struct {
	root  string
	index map[string][]string
}

func NewFileCollector(root string) (*FileCollector, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve project root: %w", err)
	}

	info, err := os.Stat(absRoot)
	if err != nil {
		return nil, fmt.Errorf("project root: %w", err)
	}

	if !info.IsDir() {
		return nil, fmt.Errorf("project root is not a directory")
	}

	collector := &FileCollector{
		root:  absRoot,
		index: make(map[string][]string),
	}

	err = filepath.WalkDir(absRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.IsDir() {
			return nil
		}

		if !entry.Type().IsRegular() {
			return nil
		}

		relPath, err := filepath.Rel(absRoot, path)
		if err != nil {
			return err
		}

		collector.index[filepath.Base(path)] = append(
			collector.index[filepath.Base(path)],
			relPath,
		)

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("index project files: %w", err)
	}

	for name := range collector.index {
		sort.Strings(collector.index[name])
	}

	return collector, nil
}

func (c *FileCollector) FindFiles(name string) []string {
	name = cleanInput(name)

	if name == "" {
		return nil
	}

	// Сначала проверяем точный относительный путь.
	if !filepath.IsAbs(name) {
		candidate := filepath.Join(c.root, filepath.Clean(name))

		rel, err := filepath.Rel(c.root, candidate)
		if err == nil &&
			rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) {

			info, err := os.Stat(candidate)
			if err == nil {
				// Если указана папка, собираем все файлы внутри неё.
				if info.IsDir() {
					var files []string

					err := filepath.WalkDir(
						candidate,
						func(path string, entry os.DirEntry, err error) error {
							if err != nil {
								return err
							}

							if entry.IsDir() || !entry.Type().IsRegular() {
								return nil
							}

							relPath, err := filepath.Rel(c.root, path)
							if err != nil {
								return err
							}

							files = append(files, relPath)

							return nil
						},
					)

					if err == nil {
						sort.Strings(files)
						return files
					}

					fmt.Fprintf(
						os.Stderr,
						"[ERROR] Не удалось прочитать папку %s: %v\n",
						name,
						err,
					)

					return nil
				}

				// Если указан обычный файл.
				if info.Mode().IsRegular() {
					return []string{rel}
				}
			}
		}
	}

	// Если точный путь не найден, ищем по имени файла.
	return c.index[filepath.Base(name)]
}

func (c *FileCollector) Collect(files []string, output io.Writer) error {
	found := 0
	missing := 0

	for _, name := range files {
		matchedFiles := c.FindFiles(name)

		if len(matchedFiles) == 0 {
			fmt.Fprintf(os.Stderr, "[NOT FOUND] %s\n", name)
			missing++
			continue
		}

		for _, relPath := range matchedFiles {
			fullPath := filepath.Join(c.root, relPath)

			content, err := os.ReadFile(fullPath)
			if err != nil {
				fmt.Fprintf(os.Stderr, "[ERROR] %s: %v\n", relPath, err)
				continue
			}

			content = []byte(strings.ReplaceAll(
				string(content),
				"\uFEFF",
				"",
			))

			fmt.Fprintf(
				output,
				"========================================\n"+
					"FILE: %s\n"+
					"========================================\n",
				filepath.ToSlash(relPath),
			)

			if _, err := output.Write(content); err != nil {
				return err
			}

			if len(content) == 0 || content[len(content)-1] != '\n' {
				fmt.Fprintln(output)
			}

			fmt.Fprintln(output)

			found++
			fmt.Fprintf(os.Stderr, "[OK] %s\n", relPath)
		}
	}

	fmt.Fprintf(
		os.Stderr,
		"\nЗавершено: найдено %d файлов, не найдено %d записей.\n",
		found,
		missing,
	)

	return nil
}

func main() {
	root := flag.String("root", ".", "Корень проекта")
	output := flag.String("out", "file-collector.txt", "Файл результата")

	flag.Parse()

	collector, err := NewFileCollector(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Ошибка:", err)
		os.Exit(1)
	}

	for {
		fmt.Println("\n========================================")
		fmt.Println("Введите список файлов.")
		fmt.Println("Для завершения списка нажмите Enter на пустой строке.")
		fmt.Println("Для выхода нажмите Ctrl+C.")
		fmt.Println("========================================")

		files, err := readFileList()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Ошибка чтения:", err)
			continue
		}

		if len(files) == 0 {
			fmt.Println("Список файлов пуст. Повторите ввод.")
			continue
		}

		result, err := os.Create(*output)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Ошибка создания файла:", err)
			continue
		}

		fmt.Println("\nПоиск файлов...")

		err = collector.Collect(files, result)

		closeErr := result.Close()

		if err != nil {
			fmt.Fprintln(os.Stderr, "Ошибка:", err)
			continue
		}

		if closeErr != nil {
			fmt.Fprintln(os.Stderr, "Ошибка закрытия файла:", closeErr)
			continue
		}

		fmt.Printf("\nРезультат сохранён: %s\n", *output)
	}
}

func readFileList() ([]string, error) {
	fmt.Println("Введите список файлов.")
	fmt.Println("Для завершения нажмите Enter на пустой строке.")
	fmt.Println()

	scanner := bufio.NewScanner(os.Stdin)

	var files []string

	for {
		fmt.Print("> ")

		if !scanner.Scan() {
			break
		}

		line := cleanInput(scanner.Text())

		if line == "" {
			break
		}

		files = append(files, parseFileNames(line)...)
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	return files, nil
}

func parseFileNames(line string) []string {
	line = cleanInput(line)
	if line == "" {
		return nil
	}

	pattern := regexp.MustCompile(
		`[a-zA-Z0-9_.-]+(?:[\\/][a-zA-Z0-9_.-]+)*[\\/]?`,
	)

	matches := pattern.FindAllString(line, -1)

	var result []string
	seen := make(map[string]struct{})

	for _, match := range matches {
		match = strings.TrimSpace(match)
		match = strings.Trim(match, "`\"'")

		if match == "" {
			continue
		}

		// Убираем повторяющиеся пути.
		key := filepath.Clean(match)
		if _, exists := seen[key]; exists {
			continue
		}

		seen[key] = struct{}{}
		result = append(result, match)
	}

	return result
}

func cleanInput(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}

		return r
	}, value)

	return strings.TrimSpace(value)
}
