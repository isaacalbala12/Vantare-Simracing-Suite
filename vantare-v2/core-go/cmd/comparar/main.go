package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"vantare/core/internal/core/frenterust"
)

type args []string

func (a *args) String() string         { return strings.Join(*a, " ") }
func (a *args) Set(value string) error { *a = append(*a, value); return nil }

type source struct {
	reader io.Reader
	close  func() error
	abort  func()
}

func open(path string) (source, error) {
	file, err := os.Open(path)
	if err != nil {
		return source{}, err
	}
	if !strings.EqualFold(filepath.Ext(path), ".gz") {
		return source{reader: file, close: file.Close}, nil
	}
	compressed, err := gzip.NewReader(file)
	if err != nil {
		file.Close()
		return source{}, err
	}
	return source{reader: compressed, close: func() error { return errors.Join(compressed.Close(), file.Close()) }}, nil
}

func start(program string, argv args, recording string) (source, error) {
	input, err := os.Open(recording)
	if err != nil {
		return source{}, err
	}
	defer input.Close()
	cmd := exec.Command(program, argv...)
	cmd.Stdin, cmd.Stderr = input, os.Stderr
	output, err := cmd.StdoutPipe()
	if err != nil {
		return source{}, err
	}
	if err := cmd.Start(); err != nil {
		return source{}, err
	}
	return source{reader: output, abort: func() { cmd.Process.Kill() }, close: func() error {
		// Closing stdout also unblocks a writer if parsing failed.
		output.Close()
		return cmd.Wait()
	}}, nil
}

type difference struct {
	photo                int
	field, rust, goValue string
}
type comparison struct {
	first       difference
	differences int
	photos      int
}

func (c *comparison) add(field, rust, goValue string) {
	if field == "" {
		field = "/"
	}
	if c.differences == 0 {
		c.first = difference{c.photos, field, rust, goValue}
	}
	c.differences++
}

func value(v any) string {
	encoded, _ := json.Marshal(v)
	return string(encoded)
}

func (c *comparison) fields(path string, rust, goValue any) {
	switch left := rust.(type) {
	case map[string]any:
		if right, ok := goValue.(map[string]any); ok {
			keys := make([]string, 0, len(left)+len(right))
			for key := range left {
				keys = append(keys, key)
			}
			for key := range right {
				if _, ok := left[key]; !ok {
					keys = append(keys, key)
				}
			}
			slices.Sort(keys)
			for _, key := range keys {
				field := path + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
				a, hasA := left[key]
				b, hasB := right[key]
				switch {
				case !hasA:
					c.add(field, "<ausente>", value(b))
				case !hasB:
					c.add(field, value(a), "<ausente>")
				default:
					c.fields(field, a, b)
				}
			}
			return
		}
	case []any:
		if right, ok := goValue.([]any); ok {
			for i := range max(len(left), len(right)) {
				field := path + "/" + strconv.Itoa(i)
				switch {
				case i >= len(left):
					c.add(field, "<ausente>", value(right[i]))
				case i >= len(right):
					c.add(field, value(left[i]), "<ausente>")
				default:
					c.fields(field, left[i], right[i])
				}
			}
			return
		}
	}
	if a, b := value(rust), value(goValue); a != b {
		c.add(path, a, b)
	}
}

func decode(line []byte) (any, error) {
	if !json.Valid(line) {
		return nil, errors.New("JSON inválido")
	}
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	var v any
	err := decoder.Decode(&v)
	return v, err
}

// compare compara línea a línea. Con rules, comprueba antes los cambios
// declarados frente a Rust y los deshace.
func compare(rust, goOutput io.Reader, rules *frenterust.Summary) (comparison, error) {
	r, g := bufio.NewReader(rust), bufio.NewReader(goOutput)
	var result comparison
	for {
		a, errA := r.ReadBytes('\n')
		b, errB := g.ReadBytes('\n')
		if errA != nil && errA != io.EOF {
			return result, fmt.Errorf("Rust: %w", errA)
		}
		if errB != nil && errB != io.EOF {
			return result, fmt.Errorf("Go: %w", errB)
		}
		if len(a) == 0 && len(b) == 0 {
			break
		}
		result.photos++
		if rules != nil && len(a) > 0 && len(b) > 0 {
			ruled, err := rules.Check(a, bytes.TrimSuffix(b, []byte("\n")))
			if err != nil {
				return result, fmt.Errorf("foto %d: %w", result.photos, err)
			}
			if bytes.HasSuffix(b, []byte("\n")) {
				ruled = append(slices.Clip(ruled), '\n')
			}
			b = ruled
		}
		if bytes.Equal(a, b) && json.Valid(a) {
			continue
		}
		var left, right any
		if len(a) > 0 {
			var err error
			left, err = decode(a)
			if err != nil {
				return result, fmt.Errorf("Rust, foto %d: %w", result.photos, err)
			}
		}
		if len(b) > 0 {
			var err error
			right, err = decode(b)
			if err != nil {
				return result, fmt.Errorf("Go, foto %d: %w", result.photos, err)
			}
		}
		switch {
		case len(a) == 0:
			result.add("/", "<foto ausente>", value(right))
		case len(b) == 0:
			result.add("/", value(left), "<foto ausente>")
		default:
			before := result.differences
			result.fields("", left, right)
			if result.differences == before {
				result.add("/ (serialización)", strconv.Quote(string(a)), strconv.Quote(string(b)))
			}
		}
	}
	if result.photos == 0 {
		return result, errors.New("ambas salidas están vacías")
	}
	return result, nil
}

func run(argv []string, out, stderr io.Writer) int {
	flags := flag.NewFlagSet("comparar", flag.ContinueOnError)
	flags.SetOutput(stderr)
	rust := flags.String("rust", "", "salida Rust en JSONL o JSONL.GZ")
	goFile := flags.String("go", "", "salida Go en JSONL o JSONL.GZ")
	rustProgram := flags.String("rust-programa", "", "ejecutable Rust")
	goProgram := flags.String("go-programa", "", "ejecutable Go")
	recording := flags.String("grabacion", "", "archivo que reciben por stdin los ejecutables")
	name := flags.String("corpus", "", "golden LMU cuya salida Go se calcula aquí: lmu o lmu47")
	testdata := flags.String("testdata", "testdata", "carpeta vantare-v2/testdata, con -corpus")
	var rustArgs, goArgs args
	flags.Var(&rustArgs, "rust-arg", "argumento Rust, repetible")
	flags.Var(&goArgs, "go-arg", "argumento Go, repetible")
	if err := flags.Parse(argv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	alone := *goFile == "" && *rustProgram == "" && *goProgram == "" && *recording == "" && len(rustArgs)+len(goArgs) == 0
	computed := *name != "" && *rust != "" && alone
	files := *name == "" && *rust != "" && *goFile != "" && *rustProgram == "" && *goProgram == "" && *recording == "" && len(rustArgs)+len(goArgs) == 0
	live := *name == "" && (*rust != "") != (*rustProgram != "") && *goProgram != "" && *recording != "" && *goFile == "" && (*rustProgram != "" || len(rustArgs) == 0)
	if flags.NArg() != 0 || (!files && !live && !computed) {
		flags.Usage()
		return 2
	}
	get := func(path, program string, argv args) (source, error) {
		if program != "" {
			return start(program, argv, *recording)
		}
		return open(path)
	}
	left, err := get(*rust, *rustProgram, rustArgs)
	if err != nil {
		fmt.Fprintf(stderr, "Rust: %v\n", err)
		return 2
	}
	var right source
	if computed {
		right.close = func() error { return nil }
		right.reader, err = corpus(*name, *testdata)
	} else {
		right, err = get(*goFile, *goProgram, goArgs)
	}
	if err != nil {
		if left.abort != nil {
			left.abort()
		}
		left.close()
		fmt.Fprintf(stderr, "Go: %v\n", err)
		return 2
	}
	var rules *frenterust.Summary
	if computed {
		rules = &frenterust.Summary{}
	}
	result, err := compare(left.reader, right.reader, rules)
	if err != nil {
		if left.abort != nil {
			left.abort()
		}
		if right.abort != nil {
			right.abort()
		}
	}
	rustErr, goErr := left.close(), right.close()
	for _, failure := range []struct {
		name string
		err  error
	}{{"comparación", err}, {"Rust", rustErr}, {"Go", goErr}} {
		if failure.err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", failure.name, failure.err)
		}
	}
	if err != nil || rustErr != nil || goErr != nil {
		return 2
	}
	if result.differences != 0 {
		first := result.first
		fmt.Fprintf(out, "Foto %d, campo %s\nRust: %s\nGo: %s\n", first.photo, first.field, first.rust, first.goValue)
	}
	if rules != nil && rules.Photos != 0 {
		fmt.Fprint(out, rules)
	}
	fmt.Fprintf(out, "%d diferencias en %d fotos\n", result.differences, result.photos)
	if result.differences != 0 {
		return 1
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
