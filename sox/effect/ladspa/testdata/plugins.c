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

// Plugins for the tests, in the format of ladspa.h 1.1. The test compiles this file more than one time:
//   SINGLE   The library has only the plugin "amplify".
//   EMPTY    The library has no plugins.
//   RATE     A limit of the plugin "defaults" is a factor for the sample rate. The result is the same at 44100 Hz.
#include <stdlib.h>

enum { IN = 1, OUT = 2, CONTROL = 4, AUDIO = 8 };
enum { SAMPLE_RATE = 0x8, LOGARITHMIC = 0x10 };
enum { MINIMUM = 0x40, LOW = 0x80, MIDDLE = 0xc0, HIGH = 0x100, MAXIMUM = 0x140, ZERO = 0x200, ONE = 0x240,
	HUNDRED = 0x280, A4 = 0x2c0 };
enum { MAX_PORTS = 12, DELAY = 100 };

typedef struct {
	int hints;
	float low, high;
} port_range;

// These are the values of an instance.
typedef struct {
	float *ports[MAX_PORTS];
	float delay[DELAY];
	unsigned long position, rate;
	int active;
} state;

typedef struct descriptor {
	unsigned long id;
	const char *label;
	int properties;
	const char *name, *maker, *copyright;
	unsigned long port_count;
	const int *ports;
	const char *const *port_names;
	const port_range *port_ranges;
	void *data;
	void *(*instantiate)(const struct descriptor *, unsigned long rate);
	void (*connect_port)(void *, unsigned long port, float *);
	void (*activate)(void *);
	void (*run)(void *, unsigned long frames);
	void (*run_adding)(void *, unsigned long frames);
	void (*set_run_adding_gain)(void *, float);
	void (*deactivate)(void *);
	void (*cleanup)(void *);
} descriptor;

static void *instantiate(const descriptor *d, unsigned long rate) {
	state *s = calloc(1, sizeof(state));
	s->rate = rate;
	return s;
}
static void *fail(const descriptor *d, unsigned long rate) { return NULL; }
static void connect_port(void *h, unsigned long port, float *p) { ((state *)h)->ports[port] = p; }
static void activate(void *h) { ((state *)h)->active = 1; }
static void deactivate(void *h) {
	if (!((state *)h)->active) abort();
	((state *)h)->active = 0;
}
static void cleanup(void *h) {
	if (((state *)h)->active) abort();
	free(h);
}

// amplify: ports are gain, input, output.
static void run_amplify(void *h, unsigned long frames) {
	float **p = ((state *)h)->ports;
	for (unsigned long i = 0; i < frames; i++) p[2][i] = p[1][i] * p[0][0];
}

// cross: ports are input 1, input 2, output 1, output 2.
static void run_cross(void *h, unsigned long frames) {
	float **p = ((state *)h)->ports;
	for (unsigned long i = 0; i < frames; i++) {
		p[2][i] = p[1][i];
		p[3][i] = p[0][i];
	}
}

// mix: ports are input 1, input 2, output.
static void run_mix(void *h, unsigned long frames) {
	float **p = ((state *)h)->ports;
	for (unsigned long i = 0; i < frames; i++) p[2][i] = p[0][i] * .5f + p[1][i] * .5f;
}

// late: ports are input, output, latency.
static void run_late(void *h, unsigned long frames) {
	state *s = h;
	for (unsigned long i = 0; i < frames; i++) {
		float value = s->ports[0][i];
		s->ports[1][i] = s->delay[s->position];
		s->delay[s->position] = value;
		s->position = (s->position + 1) % DELAY;
	}
	*s->ports[2] = DELAY;
}

// saw: makes a sound without an input. The port is the output.
static void run_saw(void *h, unsigned long frames) {
	state *s = h;
	for (unsigned long i = 0; i < frames; i++) s->ports[0][i] = (s->position++ % 200) / 200.f;
}

// defaults: the ports are the output and some control ports. Each part of the output shows one of the control values.
static void run_defaults(void *h, unsigned long frames) {
	state *s = h;
	for (unsigned long i = 0; i < frames; i++) {
		s->ports[0][i] = *s->ports[1 + s->position % 10] / 1024;
		s->position++;
	}
}

// bad_latency: ports are input, output, latency.
static void run_bad_latency(void *h, unsigned long frames) { *((state *)h)->ports[2] = -1; }

// meter: the port is an input.
static void run_meter(void *h, unsigned long frames) {}

#define ENTRY(LABEL, INSTANTIATE, RUN, RANGES, NAMES) \
	{0, #LABEL, 0, #LABEL, "", "None", sizeof LABEL##_ports / sizeof(int), LABEL##_ports, NAMES, RANGES, 0, INSTANTIATE, \
	 connect_port, activate, RUN, 0, 0, deactivate, cleanup}

static const char *const names[MAX_PORTS] = {"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"};
static const char *const latency_names[] = {"in", "out", "latency"};
static const port_range no_ranges[MAX_PORTS];
static const port_range default_ranges[MAX_PORTS] = {
	{0}, {ZERO}, {ONE}, {HUNDRED}, {A4}, {MINIMUM, 3, 48}, {MAXIMUM, 3, 48}, {LOW, 3, 48}, {MIDDLE | LOGARITHMIC, 3, 48},
	{HIGH | LOGARITHMIC, 3, 48},
#ifdef RATE
	{HIGH | SAMPLE_RATE, 0, .01f},
#else
	{HIGH, 0, 441},
#endif
};

static const int amplify_ports[] = {IN | CONTROL, IN | AUDIO, OUT | AUDIO};
static const int cross_ports[] = {IN | AUDIO, IN | AUDIO, OUT | AUDIO, OUT | AUDIO};
static const int mix_ports[] = {IN | AUDIO, IN | AUDIO, OUT | AUDIO};
static const int late_ports[] = {IN | AUDIO, OUT | AUDIO, OUT | CONTROL};
static const int saw_ports[] = {OUT | AUDIO};
static const int defaults_ports[] = {OUT | AUDIO, IN | CONTROL, IN | CONTROL, IN | CONTROL, IN | CONTROL, IN | CONTROL,
	IN | CONTROL, IN | CONTROL, IN | CONTROL, IN | CONTROL, IN | CONTROL};
static const int fail_ports[] = {IN | AUDIO, OUT | AUDIO};
static const int meter_ports[] = {IN | AUDIO};
static const int two_ways_ports[] = {IN | OUT | AUDIO};
static const int two_types_ports[] = {IN | CONTROL | AUDIO};

static const descriptor plugins[] = {
	ENTRY(amplify, instantiate, run_amplify, no_ranges, names),
	ENTRY(cross, instantiate, run_cross, no_ranges, names),
	ENTRY(mix, instantiate, run_mix, no_ranges, names),
	ENTRY(late, instantiate, run_late, no_ranges, latency_names),
	ENTRY(saw, instantiate, run_saw, no_ranges, names),
	ENTRY(defaults, instantiate, run_defaults, default_ranges, names),
	{0, "bad_latency", 0, "", "", "", 3, late_ports, latency_names, no_ranges, 0, instantiate, connect_port, activate,
	 run_bad_latency, 0, 0, deactivate, cleanup},
	ENTRY(fail, fail, run_meter, no_ranges, names),
	ENTRY(meter, instantiate, run_meter, no_ranges, names),
	ENTRY(two_ways, instantiate, run_meter, no_ranges, names),
	ENTRY(two_types, instantiate, run_meter, no_ranges, names),
};

const descriptor *ladspa_descriptor(unsigned long index) {
#if defined(EMPTY)
	return NULL;
#elif defined(SINGLE)
	return index ? NULL : plugins;
#else
	return index < sizeof plugins / sizeof *plugins ? plugins + index : NULL;
#endif
}
