package lsp

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"io"
	"unicode/utf16"

	"github.com/microsoft/go-winmd/winmd"
)

type graphILCall struct {
	name       string
	kind       FiveMEventKind
	resourceOp string
	convarDir  FiveMContractDirection
}

func graphILConvarDirection(m *winmd.Metadata, token uint32, argument string) FiveMContractDirection {
	if token>>24 != 0x0a || token&0xffffff == 0 {
		return ""
	}
	member, err := m.Tables.MemberRef.At(winmd.Index((token & 0xffffff) - 1))
	if err != nil || member.Class.Tag != winmd.MemberRefParent_TypeRef {
		return ""
	}
	typ, err := m.Tables.TypeRef.At(member.Class.Index)
	if err != nil || typ.Namespace.String() != "CitizenFX.Core.Native" || typ.Name.String() != "API" {
		return ""
	}
	switch member.Name.String() {
	case "SetConvar", "SetConvarReplicated", "SetConvarServerInfo":
		if argument == "string" && bytes.Equal(member.Signature, []byte{0x00, 0x02, 0x01, 0x0e, 0x0e}) {
			return FiveMContractLuaToHost
		}
	case "GetConvar":
		if argument == "string" && bytes.Equal(member.Signature, []byte{0x00, 0x02, 0x0e, 0x0e, 0x0e}) {
			return FiveMContractHostToLua
		}
	case "GetConvarInt":
		if argument == "int" && bytes.Equal(member.Signature, []byte{0x00, 0x02, 0x08, 0x0e, 0x08}) {
			return FiveMContractHostToLua
		}
	case "GetConvarBool":
		if argument == "int" && bytes.Equal(member.Signature, []byte{0x00, 0x02, 0x02, 0x0e, 0x02}) {
			return FiveMContractHostToLua
		}
	case "GetConvarFloat":
		if argument == "float" && bytes.Equal(member.Signature, []byte{0x00, 0x02, 0x0c, 0x0e, 0x0c}) {
			return FiveMContractHostToLua
		}
	}
	return ""
}

// graphILOperandSize describes ECMA-335 instruction operands; unknown opcodes stop the method scan.
func graphILOperandSize(op uint16) (int, bool) {
	switch op {
	case 0x45:
		return -1, true
	case 0x0, 0x1, 0x2, 0x3, 0x4, 0x5, 0x6, 0x7, 0x8, 0x9, 0xa, 0xb, 0xc, 0xd, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x25, 0x26, 0x2a, 0x46, 0x47, 0x48, 0x49, 0x4a, 0x4b, 0x4c, 0x4d, 0x4e, 0x4f, 0x50, 0x51, 0x52, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59, 0x5a, 0x5b, 0x5c, 0x5d, 0x5e, 0x5f, 0x60, 0x61, 0x62, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69, 0x6a, 0x6b, 0x6c, 0x6d, 0x6e, 0x76, 0x7a, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89, 0x8a, 0x8b, 0x8e, 0x90, 0x91, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0x9b, 0x9c, 0x9d, 0x9e, 0x9f, 0xa0, 0xa1, 0xa2, 0xb3, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xc3, 0xd1, 0xd2, 0xd3, 0xd4, 0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xdb, 0xdc, 0xdf, 0xe0, 0xfe00, 0xfe01, 0xfe02, 0xfe03, 0xfe04, 0xfe05, 0xfe0f, 0xfe11, 0xfe13, 0xfe14, 0xfe17, 0xfe18, 0xfe1a, 0xfe1d, 0xfe1e:
		return 0, true
	case 0xe, 0xf, 0x10, 0x11, 0x12, 0x13, 0x1f, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f, 0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0xde, 0xfe12, 0xfe19:
		return 1, true
	case 0xfe09, 0xfe0a, 0xfe0b, 0xfe0c, 0xfe0d, 0xfe0e:
		return 2, true
	case 0x20, 0x22, 0x27, 0x28, 0x29, 0x38, 0x39, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x3f, 0x40, 0x41, 0x42, 0x43, 0x44, 0x6f, 0x70, 0x71, 0x72, 0x73, 0x74, 0x75, 0x79, 0x7b, 0x7c, 0x7d, 0x7e, 0x7f, 0x80, 0x81, 0x8c, 0x8d, 0x8f, 0xa3, 0xa4, 0xa5, 0xc2, 0xc6, 0xd0, 0xdd, 0xfe06, 0xfe07, 0xfe15, 0xfe16, 0xfe1c:
		return 4, true
	case 0x21, 0x23:
		return 8, true
	}
	return 0, false
}

// graphILString resolves a #US token, including its compressed length prefix.
func graphILString(heap winmd.USHeap, token uint32) string {
	if token>>24 != 0x70 {
		return ""
	}
	data, err := winmd.BlobHeap(heap).Bytes(token & 0xffffff)
	if err != nil || len(data) < 1 || len(data)%2 != 1 {
		return ""
	}
	chars := make([]uint16, (len(data)-1)/2)
	for i := range chars {
		chars[i] = binary.LittleEndian.Uint16(data[i*2:])
	}
	return string(utf16.Decode(chars))
}

// graphILMethod reads a bounded method body, rejecting malformed or native bodies.
func graphILMethod(file *pe.File, rva uint32) []byte {
	for _, section := range file.Sections {
		if rva < section.VirtualAddress || uint64(rva)-uint64(section.VirtualAddress) >= uint64(section.Size) || section.Size > 16<<20 {
			continue
		}
		reader := section.Open()
		if _, err := reader.Seek(int64(rva-section.VirtualAddress), io.SeekStart); err != nil {
			return nil
		}
		var first [12]byte
		n, err := io.ReadFull(reader, first[:])
		if err != nil && err != io.ErrUnexpectedEOF {
			return nil
		}
		var header, length int
		switch first[0] & 3 {
		case 2:
			header, length = 1, int(first[0]>>2)
		case 3:
			if n < 12 {
				return nil
			}
			header = int(binary.LittleEndian.Uint16(first[:2])>>12) * 4
			length = int(binary.LittleEndian.Uint32(first[4:8]))
			if header < 12 {
				return nil
			}
		default:
			return nil
		}
		offset := uint64(rva-section.VirtualAddress) + uint64(header)
		if offset+uint64(length) > uint64(section.Size) || length > 16<<20 {
			return nil
		}
		if _, err := reader.Seek(int64(offset), io.SeekStart); err != nil {
			return nil
		}
		code := make([]byte, length)
		if _, err := io.ReadFull(reader, code); err != nil {
			return nil
		}
		return code
	}
	return nil
}

func graphILCallKind(m *winmd.Metadata, token uint32) FiveMEventKind {
	if token>>24 != 0x0a || token&0xffffff == 0 {
		return 0
	}
	member, err := m.Tables.MemberRef.At(winmd.Index((token & 0xffffff) - 1))
	if err != nil || member.Class.Tag != winmd.MemberRefParent_TypeRef {
		return 0
	}
	typ, err := m.Tables.TypeRef.At(member.Class.Index)
	if err != nil || typ.Namespace.String() != "CitizenFX.Core" {
		return 0
	}
	name, class := member.Name.String(), typ.Name.String()
	if class != "BaseScript" && class != "Player" {
		return 0
	}
	// These are the known CitizenFX signatures: (string, object[]) -> void.
	if !bytes.Equal(member.Signature, []byte{0x00, 0x02, 0x01, 0x0e, 0x1d, 0x1c}) && !bytes.Equal(member.Signature, []byte{0x20, 0x02, 0x01, 0x0e, 0x1d, 0x1c}) {
		return 0
	}
	switch {
	case class == "BaseScript" && name == "TriggerServerEvent":
		return FiveMEventTriggerServer
	case class == "BaseScript" && name == "TriggerClientEvent":
		return FiveMEventTriggerClient
	case class == "BaseScript" && name == "TriggerEvent":
		return FiveMEventTriggerLocal
	case class == "Player" && name == "TriggerEvent":
		return FiveMEventTriggerClient
	}
	return 0
}

func graphILResourceOperation(m *winmd.Metadata, token uint32, arguments int) string {
	if token>>24 != 0x0a || token&0xffffff == 0 {
		return ""
	}
	member, err := m.Tables.MemberRef.At(winmd.Index((token & 0xffffff) - 1))
	if err != nil || member.Class.Tag != winmd.MemberRefParent_TypeRef {
		return ""
	}
	typ, err := m.Tables.TypeRef.At(member.Class.Index)
	if err != nil || typ.Namespace.String() != "CitizenFX.Core.Native" || typ.Name.String() != "API" {
		return ""
	}
	name := member.Name.String()
	switch name {
	case "StartResource", "StopResource":
		if arguments == 1 && bytes.Equal(member.Signature, []byte{0x00, 0x01, 0x02, 0x0e}) {
			return name
		}
	case "GetResourceState", "GetResourcePath":
		if arguments == 1 && bytes.Equal(member.Signature, []byte{0x00, 0x01, 0x0e, 0x0e}) {
			return name
		}
	case "LoadResourceFile":
		if arguments == 2 && bytes.Equal(member.Signature, []byte{0x00, 0x02, 0x0e, 0x0e, 0x0e}) {
			return name
		}
	case "GetNumResourceMetadata":
		if arguments == 2 && bytes.Equal(member.Signature, []byte{0x00, 0x02, 0x08, 0x0e, 0x0e}) {
			return name
		}
	case "GetResourceMetadata":
		if arguments == 3 && bytes.Equal(member.Signature, []byte{0x00, 0x03, 0x0e, 0x0e, 0x0e, 0x08}) {
			return name
		}
	}
	return ""
}

func graphILObjectType(m *winmd.Metadata, token uint32) bool {
	if token>>24 != 0x01 || token&0xffffff == 0 {
		return false
	}
	typ, err := m.Tables.TypeRef.At(winmd.Index((token & 0xffffff) - 1))
	return err == nil && typ.Namespace.String() == "System" && typ.Name.String() == "Object"
}

// graphILEmptyObjectArray recognizes the generic System.Array.Empty<object>() call.
func graphILEmptyObjectArray(m *winmd.Metadata, token uint32) bool {
	if token>>24 != 0x2b || token&0xffffff == 0 {
		return false
	}
	spec, err := m.Tables.MethodSpec.At(winmd.Index((token & 0xffffff) - 1))
	if err != nil || spec.Method.Tag != winmd.MethodDefOrRef_MemberRef || !bytes.Equal(spec.Instantiation, []byte{0x0a, 0x01, 0x1c}) {
		return false
	}
	member, err := m.Tables.MemberRef.At(spec.Method.Index)
	if err != nil || member.Class.Tag != winmd.MemberRefParent_TypeRef || member.Name.String() != "Empty" || !bytes.Equal(member.Signature, []byte{0x10, 0x01, 0x00, 0x1d, 0x1e, 0x00}) {
		return false
	}
	typ, err := m.Tables.TypeRef.At(member.Class.Index)
	return err == nil && typ.Namespace.String() == "System" && typ.Name.String() == "Array"
}

func graphILField(m *winmd.Metadata, token uint32, static bool) bool {
	if token&0xffffff == 0 {
		return false
	}
	index := winmd.Index((token & 0xffffff) - 1)
	switch token >> 24 {
	case 0x04:
		field, err := m.Tables.Field.At(index)
		return err == nil && (field.Flags&0x10 != 0) == static
	case 0x0a:
		member, err := m.Tables.MemberRef.At(index)
		return err == nil && len(member.Signature) > 0 && member.Signature[0] == 0x06
	}
	return false
}

// graphILCalls accepts only a literal string followed by an object-array construction
// with simple argument loads. Any control flow or unfamiliar instruction resets it.
func graphILCalls(code []byte, m *winmd.Metadata) []graphILCall {
	var result []graphILCall
	var name, lastName string
	state := 0
	for pos := 0; pos < len(code); {
		op := uint16(code[pos])
		pos++
		if op == 0xfe {
			if pos >= len(code) {
				break
			}
			op = 0xfe00 | uint16(code[pos])
			pos++
		}
		size, ok := graphILOperandSize(op)
		if !ok {
			break
		}
		if size < 0 {
			if len(code)-pos < 4 {
				break
			}
			n := uint64(binary.LittleEndian.Uint32(code[pos:]))
			if n > uint64((len(code)-pos-4)/4) {
				break
			}
			size = 4 + int(n)*4
		}
		if size > len(code)-pos {
			break
		}
		operand := code[pos : pos+size]
		pos += size
		if op == 0x72 {
			if state == 1 && name != "" {
				token := binary.LittleEndian.Uint32(operand)
				value, err := winmd.BlobHeap(m.US).Bytes(token & 0xffffff)
				if token>>24 == 0x70 && err == nil && len(value) > 0 && len(value)%2 == 1 {
					lastName = graphILString(m.US, token)
					state = 8
				} else {
					name = ""
					state = 0
				}
				continue
			}
			// A string loaded while filling the object array is an argument,
			// not a new event name.
			if state == 5 && name != "" {
				token := binary.LittleEndian.Uint32(operand)
				value, err := winmd.BlobHeap(m.US).Bytes(token & 0xffffff)
				if token>>24 != 0x70 || err != nil || len(value) < 1 || len(value)%2 != 1 {
					name = ""
					state = 0
				} else {
					state = 6
				}
				continue
			}
			name = graphILString(m.US, binary.LittleEndian.Uint32(operand))
			state = 1
			continue
		}
		if name == "" {
			continue
		}
		if state == 1 && op == 0x28 && graphILEmptyObjectArray(m, binary.LittleEndian.Uint32(operand)) {
			state = 3
			continue
		}
		if state == 1 && op == 0x28 {
			if operation := graphILResourceOperation(m, binary.LittleEndian.Uint32(operand), 1); operation != "" {
				result = append(result, graphILCall{name: name, resourceOp: operation})
			}
			name = ""
			state = 0
			continue
		}
		if state == 8 && op >= 0x15 && op <= 0x20 {
			state = 9
			continue
		}
		if state == 1 && (op == 0x16 || op == 0x17 || op == 0x18 || op == 0x1f || op == 0x20) {
			state = 2
			continue
		}
		if state == 1 && op == 0x22 {
			state = 10
			continue
		}
		if state == 2 && op == 0x28 {
			token := binary.LittleEndian.Uint32(operand)
			if direction := graphILConvarDirection(m, token, "int"); direction != "" {
				result = append(result, graphILCall{name: name, convarDir: direction})
			}
			name = ""
			state = 0
			continue
		}
		if state == 10 && op == 0x28 {
			token := binary.LittleEndian.Uint32(operand)
			if direction := graphILConvarDirection(m, token, "float"); direction != "" {
				result = append(result, graphILCall{name: name, convarDir: direction})
			}
			name = ""
			state = 0
			continue
		}
		if (state == 8 || state == 9) && op == 0x28 {
			arguments := 2
			if state == 9 {
				arguments = 3
			}
			token := binary.LittleEndian.Uint32(operand)
			if operation := graphILResourceOperation(m, token, arguments); operation != "" {
				result = append(result, graphILCall{name: name, resourceOp: operation})
			} else if direction := graphILConvarDirection(m, token, "string"); direction != "" {
				result = append(result, graphILCall{name: name, convarDir: direction})
			} else if state == 8 && lastName != "" {
				if operation := graphILResourceOperation(m, token, 1); operation != "" {
					result = append(result, graphILCall{name: lastName, resourceOp: operation})
				}
			}
			name = ""
			state = 0
			continue
		}
		if state == 1 && (op >= 0x15 && op <= 0x20) {
			state = 2
			continue
		}
		if state == 2 && op == 0x8d && graphILObjectType(m, binary.LittleEndian.Uint32(operand)) {
			state = 3
			continue
		}
		if state == 3 && (op == 0x28 || op == 0x6f) {
			kind := graphILCallKind(m, binary.LittleEndian.Uint32(operand))
			if kind != 0 {
				result = append(result, graphILCall{name: name, kind: kind})
			}
			name = ""
			continue
		}
		if state == 3 && op == 0x25 {
			state = 4
			continue
		}
		if state == 4 && op >= 0x16 && op <= 0x20 {
			state = 5
			continue
		}
		if state == 5 && ((op >= 0x02 && op <= 0x09) || (op >= 0x0e && op <= 0x0f) || (op >= 0x11 && op <= 0x12) || (op >= 0x14 && op <= 0x23)) {
			state = 6
			continue
		}
		if state == 5 && op == 0x7e && graphILField(m, binary.LittleEndian.Uint32(operand), true) {
			state = 6
			continue
		}
		if state == 6 && op == 0x7b && graphILField(m, binary.LittleEndian.Uint32(operand), false) {
			continue
		}
		if state == 6 && op == 0x8c {
			state = 7
			continue
		}
		if (state == 6 || state == 7) && op == 0xa2 {
			state = 3
			continue
		}
		name = ""
		state = 0
	}
	return result
}

func graphDotNetCalls(data []byte) (calls []graphILCall) {
	defer func() {
		if recover() != nil {
			calls = nil
		}
	}()
	if len(data) == 0 || len(data) > 16<<20 {
		return nil
	}
	file, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	defer file.Close()
	m, err := winmd.New(file)
	if err != nil {
		return nil
	}
	for i := range m.Tables.MethodDef.Indices() {
		method, err := m.Tables.MethodDef.At(i)
		if err == nil && method.RVA != 0 && method.ImplFlags&7 == 0 {
			calls = append(calls, graphILCalls(graphILMethod(file, method.RVA), m)...)
		}
	}
	return calls
}
