// refgen writes the reference tangents in this directory: it reads a <name>.mesh file that TestMikkReferenceInputs writes from standard input, runs the reference MikkTSpace on it, and prints <name>.json, one [x, y, z, sign] per vertex.
//
// It runs MikkTSpace as a baker such as Blender does on a glTF mesh, with V flipped up the image, so the sign it prints is the glTF handedness GenerateMikkTSpaceTangents writes as W. A vertex no triangle uses prints [0, 0, 0, 0]; a vertex several corners share prints the frame of its first corner, as GenerateMikkTSpaceTangents keeps.
//
// Build it against mikktspace.c and mikktspace.h from https://github.com/mmikk/MikkTSpace and regenerate each reference; the committed files come from commit 3e895b49d05ea07e4c2133156cfa94369e19e409 built with Apple clang 21 at -O2 on arm64. Other compilers can differ in the last bits of a float, far inside the test's 1e-4 tolerance.
//
//	cc -O2 -o refgen refgen.c mikktspace.c -lm
//	./refgen < uv_sphere.mesh > uv_sphere.json
//	./refgen < mirrored_sheet.mesh > mirrored_sheet.json
#include <stdio.h>
#include <stdlib.h>

#include "mikktspace.h"

typedef struct {
	int nverts, ntris;
	float *v;   // 8 floats per vertex: position, normal, UV
	int *idx;   // 3 per triangle
	float *out; // 4 per vertex
	char *done; // whether the vertex has its first corner's frame
} mesh;

static int numFaces(const SMikkTSpaceContext *c) { return ((mesh *)c->m_pUserData)->ntris; }

static int numVertsOfFace(const SMikkTSpaceContext *c, int f) { return 3; }

static const float *vert(const SMikkTSpaceContext *c, int f, int i) {
	mesh *m = c->m_pUserData;
	return m->v + 8 * m->idx[3 * f + i];
}

static void getPosition(const SMikkTSpaceContext *c, float out[], int f, int i) {
	const float *v = vert(c, f, i);
	out[0] = v[0], out[1] = v[1], out[2] = v[2];
}

static void getNormal(const SMikkTSpaceContext *c, float out[], int f, int i) {
	const float *v = vert(c, f, i);
	out[0] = v[3], out[1] = v[4], out[2] = v[5];
}

static void getTexCoord(const SMikkTSpaceContext *c, float out[], int f, int i) {
	const float *v = vert(c, f, i);
	out[0] = v[6], out[1] = 1 - v[7]; // glTF's V runs down the image; MikkTSpace's runs up it
}

static void setTSpaceBasic(const SMikkTSpaceContext *c, const float t[], float sign, int f, int i) {
	mesh *m = c->m_pUserData;
	int v = m->idx[3 * f + i];
	if (m->done[v]) {
		return;
	}
	m->done[v] = 1;
	m->out[4 * v] = t[0], m->out[4 * v + 1] = t[1], m->out[4 * v + 2] = t[2], m->out[4 * v + 3] = sign;
}

int main(void) {
	mesh m = {0};
	if (scanf("%d %d", &m.nverts, &m.ntris) != 2) {
		return 1;
	}
	m.v = malloc(sizeof(float) * 8 * m.nverts);
	m.idx = malloc(sizeof(int) * 3 * m.ntris);
	m.out = calloc(4 * m.nverts, sizeof(float));
	m.done = calloc(m.nverts, 1);
	for (int i = 0; i < 8 * m.nverts; i++) {
		if (scanf("%f", &m.v[i]) != 1) {
			return 1;
		}
	}
	for (int i = 0; i < 3 * m.ntris; i++) {
		if (scanf("%d", &m.idx[i]) != 1) {
			return 1;
		}
	}
	SMikkTSpaceInterface iface = {
		.m_getNumFaces = numFaces,
		.m_getNumVerticesOfFace = numVertsOfFace,
		.m_getPosition = getPosition,
		.m_getNormal = getNormal,
		.m_getTexCoord = getTexCoord,
		.m_setTSpaceBasic = setTSpaceBasic,
	};
	SMikkTSpaceContext ctx = {.m_pInterface = &iface, .m_pUserData = &m};
	if (!genTangSpaceDefault(&ctx)) {
		return 1;
	}
	printf("[\n");
	for (int v = 0; v < m.nverts; v++) {
		float *t = m.out + 4 * v;
		printf("  [%.9g, %.9g, %.9g, %.9g]%s\n", t[0], t[1], t[2], t[3], v + 1 < m.nverts ? "," : "");
	}
	printf("]\n");
	return 0;
}
