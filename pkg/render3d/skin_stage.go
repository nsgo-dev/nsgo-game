package render3d

import (
	"fmt"
	"strings"
)

// SkinVertexStageWGSL returns src with its vertex entry point entry skinned by a [GPUBoneTexture]: the entry reads the vertices of a [GPUFullSkinnedMesh] ([FullSkinnedVertexLayout]) instead of its own vertex struct, and its body runs unchanged on the posed position, normal and tangent. boneWGSL is inserted before the entry and declares the bone bindings and helpers ([BoneTextureWGSLAt]); pass "" when src declares them already.
//
// The entry must take one parameter named in, a struct used by no other function, whose fields are among pos, normal, uv, color, tangent and uv2. The posed normal has unit length, as [SkinVertex] returns it, or with keepNormalLength the length of the rest normal, for a shader that reads data from it.
func SkinVertexStageWGSL(src, entry, boneWGSL string, keepNormalLength bool) (string, error) {
	head := "@vertex\nfn " + entry + "(in: "
	start := strings.Index(src, head)
	if start < 0 {
		return "", fmt.Errorf("render3d: skin vertex stage: no vertex entry %s(in: ...)", entry)
	}
	rest := src[start+len(head):]
	paren := strings.Index(rest, ")")
	brace := strings.Index(rest, "{\n")
	if paren < 0 || brace < paren {
		return "", fmt.Errorf("render3d: skin vertex stage: malformed vertex entry %s", entry)
	}
	name := rest[:paren]
	if strings.Count(src, "(in: "+name+")") != 1 {
		return "", fmt.Errorf("render3d: skin vertex stage: struct %s is an input of more than one function", name)
	}
	structHead := "struct " + name + " {\n"
	structStart := strings.Index(src, structHead)
	if structStart < 0 || structStart > start {
		return "", fmt.Errorf("render3d: skin vertex stage: struct %s is not declared before %s", name, entry)
	}
	structLen := strings.Index(src[structStart:], "\n}")
	if structLen < 0 {
		return "", fmt.Errorf("render3d: skin vertex stage: unterminated struct %s", name)
	}
	structEnd := structStart + structLen + len("\n}")

	var plain, input, assign strings.Builder
	plain.WriteString(structHead)
	fmt.Fprintf(&input, "struct Skinned%s {\n\t@location(%d) joints: vec4<u32>,\n\t@location(%d) weights: vec4<f32>,\n", name, FullSkinnedJointsLocation, FullSkinnedWeightsLocation)
	hasNormal := false
	for _, line := range strings.Split(src[structStart+len(structHead):structEnd-len("\n}")], "\n") {
		decl := strings.TrimSpace(line)
		if decl == "" {
			continue
		}
		_, field, ok := strings.Cut(decl, ") ")
		fieldName, typ, okType := strings.Cut(strings.TrimSuffix(field, ","), ": ")
		if !strings.HasPrefix(decl, "@location(") || !ok || !okType {
			return "", fmt.Errorf("render3d: skin vertex stage: struct %s: unsupported field %q", name, decl)
		}
		var loc int
		switch fieldName {
		case "pos":
			loc = FullSkinnedPositionLocation
			assign.WriteString("\tin.pos = (skin_m * vec4<f32>(skin_in.pos, 1.0)).xyz;\n")
		case "normal":
			loc, hasNormal = FullSkinnedNormalLocation, true
			assign.WriteString("\tlet skin_nrm = bone_skin_transform_normal(skin_m, skin_in.normal);\n")
			if keepNormalLength {
				assign.WriteString("\tin.normal = skin_nrm * length(skin_in.normal);\n")
			} else {
				assign.WriteString("\tin.normal = skin_nrm;\n")
			}
		case "uv":
			loc = FullSkinnedUVLocation
			assign.WriteString("\tin.uv = skin_in.uv;\n")
		case "uv2":
			loc = FullSkinnedUV2Location
			assign.WriteString("\tin.uv2 = skin_in.uv2;\n")
		case "color":
			loc = FullSkinnedColorLocation
			assign.WriteString("\tin.color = skin_in.color;\n")
		case "tangent":
			if !hasNormal {
				return "", fmt.Errorf("render3d: skin vertex stage: struct %s has a tangent before its normal", name)
			}
			loc = FullSkinnedTangentLocation
			assign.WriteString("\tin.tangent = bone_skin_transform_tangent(skin_m, skin_in.tangent, skin_nrm);\n")
		default:
			return "", fmt.Errorf("render3d: skin vertex stage: struct %s: a skinned mesh has no %q attribute", name, fieldName)
		}
		fmt.Fprintf(&plain, "\t%s: %s,\n", fieldName, typ)
		fmt.Fprintf(&input, "\t@location(%d) %s: %s,\n", loc, fieldName, typ)
	}
	plain.WriteString("}")
	input.WriteString("}\n\n")

	var out strings.Builder
	out.WriteString(src[:structStart])
	out.WriteString(plain.String())
	out.WriteString(src[structEnd:start])
	if boneWGSL != "" {
		out.WriteString(boneWGSL)
		out.WriteString("\n")
	}
	out.WriteString(input.String())
	fmt.Fprintf(&out, "@vertex\nfn %s(skin_in: Skinned%s%s{\n", entry, name, rest[paren:brace])
	out.WriteString("\tlet skin_m = bone_skin_blend_matrix(skin_in.joints, skin_in.weights, skin_bones.meta.y);\n")
	fmt.Fprintf(&out, "\tvar in: %s;\n", name)
	out.WriteString(assign.String())
	out.WriteString(rest[brace+len("{\n"):])
	return out.String(), nil
}
