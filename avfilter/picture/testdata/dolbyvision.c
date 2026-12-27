/*
 * This program makes the file dolbyvision.raw, which the test TestDolbyVision needs. It converts pictures with libplacebo.
 * It needs libplacebo 7.370 or later and a Vulkan driver, such as lavapipe. Use these commands in the directory avfilter/picture:
 *
 *   mkdir /tmp/cases && DOLBYVISION_CASES=/tmp/cases go test -run 'TestDolbyVision$' .
 *   cc -o /tmp/dolbyvision testdata/dolbyvision.c $(pkg-config --cflags --libs libplacebo) -lm
 *   /tmp/dolbyvision /tmp/cases/? > testdata/dolbyvision.raw
 *
 * This file is part of ffmpeg-go.
 *
 * ffmpeg-go is free software; you can redistribute it and/or
 * modify it under the terms of the GNU Lesser General Public
 * License as published by the Free Software Foundation; either
 * version 2.1 of the License, or (at your option) any later version.
 *
 * ffmpeg-go is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
 * Lesser General Public License for more details.
 */

#include <math.h>
#include <stdio.h>
#include <stdlib.h>

#include <libplacebo/renderer.h>
#include <libplacebo/utils/upload.h>
#include <libplacebo/vulkan.h>

/* Stop the program with a message if a condition is false. */
static void check(bool condition, const char *text)
{
    if (!condition) {
        fprintf(stderr, "%s\n", text);
        exit(1);
    }
}

/* Read one number from a file. */
static double number(FILE *f)
{
    double v;
    check(fscanf(f, "%lf", &v) == 1, "the file is too short");
    return v;
}

/* Read the metadata of a picture. */
static void read_metadata(FILE *f, struct pl_dovi_metadata *m)
{
    for (int i = 0; i < 3; i++)
        m->nonlinear_offset[i] = number(f);
    for (int i = 0; i < 9; i++)
        m->nonlinear.m[i / 3][i % 3] = number(f);
    for (int i = 0; i < 9; i++)
        m->linear.m[i / 3][i % 3] = number(f);
    for (int c = 0; c < 3; c++) {
        struct pl_reshape_data *r = &m->comp[c];
        r->num_pivots = number(f);
        for (int i = 0; i < r->num_pivots; i++)
            r->pivots[i] = number(f);
        for (int i = 0; i < r->num_pivots - 1; i++) {
            r->method[i] = number(f);
            for (int j = 0; j < 3; j++)
                r->poly_coeffs[i][j] = number(f);
            r->mmr_order[i] = number(f);
            r->mmr_constant[i] = number(f);
            for (int j = 0; j < 21; j++)
                r->mmr_coeffs[i][j / 7][j % 7] = number(f);
        }
    }
    for (int c = 0; c < 3; c++) {
        m->nlq[c].offset = number(f);
        m->nlq[c].deadzone_slope = number(f);
        m->nlq[c].deadzone_threshold = number(f);
        m->nlq[c].hdr_in_max = number(f);
    }
}

/* Read a picture of a layer. The result is false if the file has no such layer. */
static bool read_layer(FILE *f, pl_gpu gpu, struct pl_frame *frame, pl_tex tex[3])
{
    int width = number(f);
    if (!width)
        return false;
    int height = number(f), location = number(f);
    *frame = (struct pl_frame) {
        .num_planes = 3,
        .repr = {
            .sys = PL_COLOR_SYSTEM_DOLBYVISION,
            .levels = PL_COLOR_LEVELS_FULL,
            .bits = {.sample_depth = 16, .color_depth = 10},
        },
        .crop = {0, 0, width, height},
    };
    for (int i = 0; i < 3; i++) {
        int w = number(f), h = number(f);
        uint16_t *data = malloc(2 * w * h);
        for (int j = 0; j < w * h; j++)
            data[j] = number(f);
        check(pl_upload_plane(gpu, &frame->planes[i], &tex[i], &(struct pl_plane_data) {
            .type = PL_FMT_UNORM, .width = w, .height = h, .component_size = {16}, .component_map = {i},
            .pixel_stride = 2, .row_stride = 2 * w, .pixels = data,
        }), "cannot send a plane to the device");
        free(data);
    }
    pl_frame_set_chroma_location(frame, location);
    return true;
}

int main(int argc, char **argv)
{
    pl_log log = pl_log_create(PL_API_VER, pl_log_params(.log_cb = pl_log_simple, .log_level = PL_LOG_WARN));
    pl_vulkan vk = pl_vulkan_create(log, pl_vulkan_params(.allow_software = true));
    check(vk, "there is no Vulkan driver");
    pl_gpu gpu = vk->gpu;
    pl_renderer renderer = pl_renderer_create(log, gpu);
    for (int i = 1; i < argc; i++) {
        FILE *f = fopen(argv[i], "r");
        check(f, argv[i]);
        struct pl_dovi_metadata metadata = {0};
        struct pl_frame base, enhancement;
        pl_tex textures[6] = {0};
        read_metadata(f, &metadata);
        check(read_layer(f, gpu, &base, textures), "there is no base layer");
        /* The two pictures have the same colors, thus libplacebo does not change the brightness. */
        struct pl_color_space color = {
            .primaries = PL_COLOR_PRIM_BT_2020, .transfer = PL_COLOR_TRC_PQ,
            .hdr = {.min_luma = PL_COLOR_HDR_BLACK, .max_luma = 10000},
        };
        base.repr.dovi = &metadata;
        base.color = color;
        if (read_layer(f, gpu, &enhancement, textures + 3)) {
            metadata.nlq_active = true;
            base.enhancement_layer = &enhancement;
        }
        fclose(f);

        int width = base.crop.x1, height = base.crop.y1;
        pl_fmt format = pl_find_named_fmt(gpu, "rgba32f");
        pl_tex out = pl_tex_create(gpu, pl_tex_params(
            .w = width, .h = height, .format = format, .renderable = true, .host_readable = true, .storable = true,
        ));
        check(out, "cannot make the output");
        struct pl_frame target = {
            .num_planes = 1,
            .planes[0] = {.texture = out, .components = 4, .component_mapping = {0, 1, 2, 3}},
            .repr = {.sys = PL_COLOR_SYSTEM_RGB, .levels = PL_COLOR_LEVELS_FULL},
            .color = color,
        };
        struct pl_render_params params = pl_render_fast_params;
        params.upscaler = params.plane_upscaler = &pl_filter_bilinear;
        check(pl_render_image(renderer, &base, &target, &params), "cannot convert the picture");
        float *pixels = malloc(16 * width * height);
        check(pl_tex_download(gpu, pl_tex_transfer_params(.tex = out, .ptr = pixels)), "cannot read the output");
        for (int j = 0; j < 4 * width * height; j++) {
            if (j % 4 == 3)
                continue;
            uint16_t v = lrintf(65535 * fminf(fmaxf(pixels[j], 0), 1));
            fwrite(&v, 2, 1, stdout);
        }
        free(pixels);
        pl_tex_destroy(gpu, &out);
        for (int j = 0; j < 6; j++)
            pl_tex_destroy(gpu, &textures[j]);
        pl_renderer_flush_cache(renderer);
    }
    pl_renderer_destroy(&renderer);
    pl_vulkan_destroy(&vk);
    pl_log_destroy(&log);
    return 0;
}
