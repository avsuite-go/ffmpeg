// Writes the Go declarations for the Vulkan interface
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

// Vulkanapi writes the Go file with the part of the Vulkan interface that a module uses.
//
// It finds the names that the Go files of the module use from the package vk. It writes these constants, structures and
// commands, and all types that they need:
//
//	go run ./tools/cmd/vulkanapi REGISTRY/vk.xml REGISTRY/video.xml gpu/vulkan
//
// The registry is the folder with that name of https://github.com/KhronosGroup/Vulkan-Headers.
package main

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("vulkanapi: ")
	if len(os.Args) < 3 {
		log.Fatal("usage: vulkanapi REGISTRY... MODULE")
	}
	last := len(os.Args) - 1
	if err := run(os.Args[1:last], os.Args[last]); err != nil {
		log.Fatal(err)
	}
}

// run writes the file for a module.
//
// Parameters:
//   - registries: the paths of the XML files.
//   - module: the folder of the module.
func run(registries []string, module string) error {
	r := &registry{types: map[string]*typeElement{}, constants: map[string]*constant{}, commands: map[string]*command{}}
	for _, path := range registries {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var document document
		if err := xml.Unmarshal(data, &document); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if err := r.add(&document); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	names, err := usedNames(module)
	if err != nil {
		return err
	}
	w := &writer{registry: r, done: map[string]bool{}}
	for _, name := range names {
		w.name(name)
	}
	return w.write(filepath.Join(module, "internal", "vk", "api.go"))
}

// usedNames returns the names that the files of a module use from the package vk. The methods of the interface are in the
// result with their names only, because the program does not know the types of the values.
//
// Parameters:
//   - module: the folder of the module.
func usedNames(module string) ([]string, error) {
	used := map[string]bool{}
	err := filepath.WalkDir(module, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".go") || filepath.Base(path) == "api.go" {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		inPackage := file.Name.Name == "vk"
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				used[n.Sel.Name] = true
			case *ast.Ident:
				if inPackage {
					used[n.Name] = true
				}
			}
			return true
		})
		return nil
	})
	names := []string{}
	for name := range used {
		names = append(names, strings.TrimPrefix(name, "command"))
	}
	slices.Sort(names)
	return names, err
}

// document is the part of the XML file that this program needs.
type document struct {
	Types    []typeElement `xml:"types>type"`
	Enums    []enums       `xml:"enums"`
	Commands []command     `xml:"commands>command"`
	Versions []feature     `xml:"feature"`
	Added    []feature     `xml:"extensions>extension"`
}

// typeElement is one type.
type typeElement struct {
	Category string   `xml:"category,attr"`
	Name     string   `xml:"name,attr"`
	Inner    string   `xml:"name"`
	Alias    string   `xml:"alias,attr"`
	Base     []string `xml:"type"`
	Members  []member `xml:"member"`
}

// member is a member of a structure or a parameter of a command.
type member struct {
	API  string   `xml:"api,attr"`
	Type string   `xml:"type"`
	Name string   `xml:"name"`
	Size []string `xml:"enum"` // The names of the constants with the numbers of elements.
	Text string   `xml:",chardata"`
}

// constant is a constant, with the attributes that give its value.
type constant struct {
	Name      string `xml:"name,attr"`
	Value     string `xml:"value,attr"`
	Bit       string `xml:"bitpos,attr"`
	Alias     string `xml:"alias,attr"`
	Extends   string `xml:"extends,attr"`
	Offset    string `xml:"offset,attr"`
	Extension int    `xml:"extnumber,attr"`
	Direction string `xml:"dir,attr"`
}

// enums is a group of constants.
type enums struct {
	Name   string     `xml:"name,attr"`
	Values []constant `xml:"enum"`
}

// command is a function.
type command struct {
	Name       string   `xml:"name,attr"`
	Alias      string   `xml:"alias,attr"`
	Result     string   `xml:"proto>type"`
	Function   string   `xml:"proto>name"`
	Parameters []member `xml:"param"`
}

// feature is a version or an extension. It adds constants.
type feature struct {
	Number  string `xml:"number,attr"`
	Require []struct {
		Values []constant `xml:"enum"`
	} `xml:"require"`
}

// registry contains the interface. The keys are the names in Go.
type registry struct {
	types     map[string]*typeElement
	constants map[string]*constant
	commands  map[string]*command
}

// add adds the contents of an XML file.
//
// Parameters:
//   - d: the contents.
func (r *registry) add(d *document) error {
	for i := range d.Types {
		t := &d.Types[i]
		t.Name = cmp.Or(t.Name, t.Inner)
		if known := r.types[typeName(t.Name)]; known == nil || known.Category == "" { // A different file can have the contents.
			r.types[typeName(t.Name)] = t
		}
	}
	for i := range d.Commands {
		c := &d.Commands[i]
		c.Name = cmp.Or(c.Name, c.Function)
		if name := strings.TrimPrefix(c.Name, "vk"); r.commands[name] == nil {
			r.commands[name] = c
		}
	}
	for _, group := range d.Enums {
		for i := range group.Values {
			group.Values[i].Extends = group.Name
			r.addConstant(&group.Values[i])
		}
	}
	for _, f := range slices.Concat(d.Versions, d.Added) {
		for _, require := range f.Require {
			for i := range require.Values {
				c := &require.Values[i]
				if c.Offset != "" {
					extension, offset := c.Extension, 0
					var err error
					if extension == 0 {
						extension, err = strconv.Atoi(f.Number)
					}
					if err == nil {
						offset, err = strconv.Atoi(c.Offset)
					}
					if err != nil {
						return fmt.Errorf("constant %s: %w", c.Name, err)
					}
					c.Value = c.Direction + strconv.Itoa(1000000000+(extension-1)*1000+offset)
				}
				r.addConstant(c)
			}
		}
	}
	return nil
}

// addConstant adds a constant if it has a value.
//
// Parameters:
//   - c: the constant.
func (r *registry) addConstant(c *constant) {
	name := constantName(c.Name)
	if r.constants[name] == nil && cmp.Or(c.Value, c.Bit, c.Alias) != "" {
		r.constants[name] = c
	}
}

// typeName converts the name of a type to Go. The constants of a set of flags have the type of the set.
//
// Parameters:
//   - name: the name, such as VkImageUsageFlagBits.
func typeName(name string) string {
	return strings.Replace(strings.TrimPrefix(name, "Vk"), "FlagBits", "Flags", 1)
}

// constantName converts the name of a constant to Go.
//
// Parameters:
//   - name: the name, such as VK_IMAGE_USAGE_STORAGE_BIT.
func constantName(name string) string {
	var b strings.Builder
	for word := range strings.SplitSeq(strings.TrimPrefix(name, "VK_"), "_") {
		switch word {
		case "BIT":
		case "KHR", "EXT", "NV", "AMD", "VP9", "AV1":
			b.WriteString(word)
		default:
			b.WriteString(word[:min(1, len(word))] + strings.ToLower(word[min(1, len(word)):]))
		}
	}
	return b.String()
}

// memberName converts the name of a member to Go. It removes the letters that show that the member is a pointer.
//
// Parameters:
//   - name: the name, such as pNext or chroma_format_idc.
func memberName(name string) string {
	if trimmed := strings.TrimLeft(name, "p"); trimmed != name && trimmed != "" && trimmed[0] >= 'A' && trimmed[0] <= 'Z' {
		name = trimmed
	}
	var b strings.Builder
	for word := range strings.SplitSeq(name, "_") {
		if word != "" {
			b.WriteString(strings.ToUpper(word[:1]) + word[1:])
		}
	}
	return b.String()
}

// basicTypes gives the Go types for the basic types of C.
var basicTypes = map[string]string{
	"void": "unsafe.Pointer", "char": "byte", "float": "float32", "double": "float64", "int": "int32", "size_t": "uint",
	"uint8_t": "uint8", "uint16_t": "uint16", "uint32_t": "uint32", "uint64_t": "uint64",
	"int8_t": "int8", "int16_t": "int16", "int32_t": "int32", "int64_t": "int64",
	"VkBool32": "Bool32", "VkFlags": "uint32", "VkFlags64": "uint64",
}

// writer collects the declarations.
type writer struct {
	*registry
	done      map[string]bool
	constants []string
	types     []string
	commands  []*command
	problems  []error
}

// name adds the declaration of a name if the interface has it.
//
// Parameters:
//   - name: the name in Go.
func (w *writer) name(name string) {
	if w.done[name] {
		return
	}
	switch {
	case w.registry.commands[name] != nil:
		w.done[name] = true
		c := w.registry.commands[name]
		w.commands = append(w.commands, c)
		signature := c
		if c.Alias != "" {
			signature = w.registry.commands[strings.TrimPrefix(c.Alias, "vk")]
			c.Parameters, c.Result = signature.Parameters, signature.Result
		}
		c.Parameters = slices.DeleteFunc(slices.Clone(c.Parameters), func(p member) bool { return !vulkanOnly(p) })
		for _, p := range c.Parameters {
			w.reference(p)
		}
	case w.registry.constants[name] != nil:
		w.done[name] = true
		w.constant(name)
	case w.registry.types[name] != nil && token.IsExported(name):
		w.done[name] = true
		w.typeDeclaration(name, w.registry.types[name])
	}
}

// vulkanOnly tells if a member is a part of the usual interface.
//
// Parameters:
//   - m: the member.
func vulkanOnly(m member) bool {
	return m.API == "" || slices.Contains(strings.Split(m.API, ","), "vulkan")
}

// constant adds a constant.
//
// Parameters:
//   - name: the name in Go.
func (w *writer) constant(name string) {
	c := w.registry.constants[name]
	for c.Alias != "" {
		c = w.registry.constants[constantName(c.Alias)]
	}
	value := c.Value
	if c.Bit != "" {
		value = "1 << " + c.Bit
	}
	switch value = strings.Trim(value, "()"); value {
	case "~0U":
		value = "1<<32 - 1"
	case "~0ULL":
		value = "1<<64 - 1"
	}
	kind := typeName(c.Extends)
	if t := w.registry.types[kind]; t == nil || t.Category != "enum" && t.Category != "bitmask" {
		kind = ""
	} else {
		w.name(kind)
	}
	w.constants = append(w.constants, fmt.Sprintf("%s %s = %s", name, kind, value))
}

// reference adds the type of a member and returns the Go type.
//
// Parameters:
//   - m: the member.
func (w *writer) reference(m member) string {
	base := basicTypes[m.Type]
	if base == "" {
		base = typeName(m.Type)
		if w.registry.types[base] == nil {
			w.problems = append(w.problems, fmt.Errorf("the type %s of %s is not known", m.Type, m.Name))
		}
		w.name(base)
	}
	stars := strings.Count(m.Text, "*")
	if m.Type == "void" {
		stars-- // An unsafe.Pointer is a pointer.
	}
	if m.Type == "VkAllocationCallbacks" {
		return "unsafe.Pointer"
	}
	dimensions := ""
	text := m.Text
	for _, size := range m.Size {
		text = strings.Replace(text, "[]", "["+w.registry.constants[constantName(size)].Value+"]", 1)
	}
	text = sizeName.ReplaceAllStringFunc(text, func(size string) string {
		return "[" + w.registry.constants[constantName(strings.Trim(size, "[]"))].Value + "]"
	})
	if start := strings.Index(text, "["); start >= 0 {
		dimensions = strings.TrimSpace(text[start:])
	}
	return dimensions + strings.Repeat("*", max(stars, 0)) + base
}

// sizeName finds a number of elements that is the name of a constant without an XML element.
var sizeName = regexp.MustCompile(`\[[A-Z]\w*\]`)

// typeDeclaration adds a type.
//
// Parameters:
//   - name: the name in Go.
//   - t: the type.
func (w *writer) typeDeclaration(name string, t *typeElement) {
	if t.Alias != "" {
		w.name(typeName(t.Alias))
		w.types = append(w.types, fmt.Sprintf("// %s is the same type as [%s].\ntype %s = %s", name, typeName(t.Alias), name, typeName(t.Alias)))
		return
	}
	var b strings.Builder
	switch t.Category {
	case "handle":
		fmt.Fprintf(&b, "// %s is the handle %s.\ntype %s uint64", name, t.Name, name)
	case "enum":
		fmt.Fprintf(&b, "// %s is the enumeration %s.\ntype %s int32", name, t.Name, name)
	case "bitmask":
		size := "uint32"
		if slices.Contains(t.Base, "VkFlags64") {
			size = "uint64"
		}
		fmt.Fprintf(&b, "// %s is a set of flags.\ntype %s %s", name, name, size)
	case "basetype":
		fmt.Fprintf(&b, "// %s is the type %s.\ntype %s %s", name, t.Name, name, basicTypes[t.Base[0]])
	case "struct":
		if t.Name == "VkAllocationCallbacks" {
			return
		}
		w.structure(&b, name, t)
	case "":
		return // A type of a window system. Its name can also be the name of a member in the module.
	default:
		w.problems = append(w.problems, fmt.Errorf("the type %s has the category %s", t.Name, t.Category))
		return
	}
	w.types = append(w.types, b.String())
}

// structure writes a structure. Go has no members that are a part of a word, thus they become one member with the name Bits
// and a constant for each part.
//
// Parameters:
//   - b: the output.
//   - name: the name in Go.
//   - t: the structure.
func (w *writer) structure(b *strings.Builder, name string, t *typeElement) {
	fmt.Fprintf(b, "// %s is the structure %s.\ntype %s struct {\n", name, t.Name, name)
	bit := 0
	for _, m := range t.Members {
		if !vulkanOnly(m) {
			continue
		}
		if _, width, ok := strings.Cut(m.Text, ":"); ok {
			if bit == 0 {
				b.WriteString("Bits uint32\n")
			}
			count, err := strconv.Atoi(strings.TrimSpace(width))
			if err != nil {
				w.problems = append(w.problems, err)
			}
			if !strings.HasPrefix(m.Name, "reserved") {
				w.constants = append(w.constants, fmt.Sprintf("%s%s = 1 << %d", name, memberName(m.Name), bit))
			}
			bit += count
			continue
		}
		fmt.Fprintf(b, "%s %s\n", memberName(m.Name), w.reference(m))
	}
	b.WriteString("}")
}

// header is the start of the file.
const header = `// The part of the Vulkan interface that this module uses
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

// Code generated by tools/cmd/vulkanapi from vk.xml and video.xml. DO NOT EDIT.
// Copyright 2015-2025 The Khronos Group Inc.
// The XML files have the Apache License 2.0 or the MIT licence.

package vk

import "unsafe"

`

// write writes the file.
//
// Parameters:
//   - path: the path of the file.
func (w *writer) write(path string) error {
	if err := errors.Join(w.problems...); err != nil {
		return err
	}
	var b bytes.Buffer
	b.WriteString(header)
	slices.Sort(w.constants)
	fmt.Fprintf(&b, "const (\n%s\n)\n\n", strings.Join(w.constants, "\n"))
	slices.Sort(w.types)
	b.WriteString(strings.Join(w.types, "\n\n"))
	b.WriteString("\n\n// These are the numbers of the commands in the table.\nconst (\n")
	for i, c := range w.commands {
		fmt.Fprintf(&b, "command%s", strings.TrimPrefix(c.Name, "vk"))
		if i == 0 {
			b.WriteString(" = iota")
		}
		b.WriteByte('\n')
	}
	b.WriteString(")\n\n// commandNames gives the names of the commands.\nvar commandNames = [...]string{\n")
	for _, c := range w.commands {
		fmt.Fprintf(&b, "%q,\n", c.Name)
	}
	b.WriteString("}\n")
	for _, c := range w.commands {
		w.method(&b, c)
	}
	source, err := format.Source(b.Bytes())
	if err != nil {
		return err
	}
	return os.WriteFile(path, source, 0o644)
}

// method writes the method for a command.
//
// Parameters:
//   - b: the output.
//   - c: the command.
func (w *writer) method(b *bytes.Buffer, c *command) {
	name := strings.TrimPrefix(c.Name, "vk")
	var parameters, arguments []string
	for _, p := range c.Parameters {
		kind := w.reference(p)
		if p.Type == "VkAllocationCallbacks" {
			arguments = append(arguments, "0")
			continue
		}
		variable := memberName(p.Name)
		variable = strings.ToLower(variable[:1]) + variable[1:]
		if token.IsKeyword(variable) {
			variable += "Value"
		}
		parameters = append(parameters, variable+" "+kind)
		switch {
		case kind == "unsafe.Pointer":
			arguments = append(arguments, "uintptr("+variable+")")
		case strings.HasPrefix(kind, "*"):
			arguments = append(arguments, "uintptr(unsafe.Pointer("+variable+"))")
		default:
			arguments = append(arguments, "uintptr("+variable+")")
		}
	}
	call := fmt.Sprintf("t.call(command%s, %s)", name, strings.Join(arguments, ", "))
	result := ""
	if c.Result != "void" {
		result = typeName(c.Result)
		if strings.HasPrefix(c.Result, "PFN_") {
			result = "uintptr" // The address of a function.
		}
		call = fmt.Sprintf("return %s(%s)", result, call)
		if known := basicTypes[c.Result]; known != "" {
			result = known
		}
	}
	fmt.Fprintf(b, "\n// %s calls the command %s.\nfunc (t *Table) %s(%s) %s {\n%s\n}\n", name, c.Name, name, strings.Join(parameters, ", "), result, call)
}
