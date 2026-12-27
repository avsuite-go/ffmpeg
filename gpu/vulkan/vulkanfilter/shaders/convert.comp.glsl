/*
 * A change of the pixel format, and of the size at the same time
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

#version 460
#pragma shader_stage(compute)

#extension GL_EXT_shader_image_load_formatted : require
#extension GL_EXT_scalar_block_layout : require
#extension GL_EXT_nonuniform_qualifier : require

layout (local_size_x_id = 253, local_size_y_id = 254, local_size_z_id = 255) in;

/* The plane and the channel of each input component. The plane is -1 if there is no component. */
layout (constant_id = 0) const int in_plane_0 = 0;
layout (constant_id = 1) const int in_plane_1 = 0;
layout (constant_id = 2) const int in_plane_2 = 0;
layout (constant_id = 3) const int in_plane_3 = -1;
layout (constant_id = 4) const int in_channel_0 = 0;
layout (constant_id = 5) const int in_channel_1 = 0;
layout (constant_id = 6) const int in_channel_2 = 0;
layout (constant_id = 7) const int in_channel_3 = 0;

/* The component in each channel of each output plane. Four bits are one channel, and 15 is no component. */
layout (constant_id = 8) const int out_plane_0 = 0xffff;
layout (constant_id = 9) const int out_plane_1 = 0xffff;
layout (constant_id = 10) const int out_plane_2 = 0xffff;
layout (constant_id = 11) const int out_plane_3 = 0xffff;
layout (constant_id = 12) const int out_planes = 1;

/* The number of pixels for one chroma sample. */
layout (constant_id = 13) const int in_sub_x = 1;
layout (constant_id = 14) const int in_sub_y = 1;
layout (constant_id = 15) const int out_sub_x = 1;
layout (constant_id = 16) const int out_sub_y = 1;

layout (constant_id = 17) const int out_levels = 255; /* The largest value of a component. */

layout (set = 0, binding = 0) uniform sampler2D input_img[];
layout (set = 0, binding = 1) uniform writeonly image2D output_img[];

layout (push_constant, scalar) uniform pushConstants {
    vec4 rows[3];         /* Each one gives an output component for the input components and the number 1. */
    vec2 crop_size;       /* The visible part of the input. The size of the full input is 1. */
    vec2 crop_offset;
    vec2 in_size;         /* The size of the full input in pixels. */
    vec2 in_chroma_loc;
    vec2 out_chroma_loc;
    float alpha_scale;
    float out_scale;      /* The value in the image for one level. */
};

int in_plane[4] = int[4](in_plane_0, in_plane_1, in_plane_2, in_plane_3);
int in_channel[4] = int[4](in_channel_0, in_channel_1, in_channel_2, in_channel_3);
int out_plane[4] = int[4](out_plane_0, out_plane_1, out_plane_2, out_plane_3);
vec2 in_sub = vec2(in_sub_x, in_sub_y);
vec2 out_sub = vec2(out_sub_x, out_sub_y);

/* Reads one component at a position. The full input has the size 1. */
float component(int c, vec2 npos)
{
    int plane = in_plane[c];
    if ((c == 1 || c == 2) && in_sub != vec2(1))
        npos = ((npos * in_size - 0.5f - in_chroma_loc) / in_sub + 0.5f) / textureSize(input_img[plane], 0);
    return texture(input_img[plane], npos)[in_channel[c]];
}

void main()
{
    ivec2 pos = ivec2(gl_GlobalInvocationID.xy);
    vec2 full_size = vec2(imageSize(output_img[0]));

    for (int i = 0; i < out_planes; i++) {
        if (any(greaterThanEqual(pos, imageSize(output_img[i]))))
            continue;

        vec2 npos = vec2(pos) + 0.5f;
        if ((i == 1 || i == 2) && out_sub != vec2(1))
            npos = vec2(pos) * out_sub + 0.5f + out_chroma_loc;
        npos = npos / full_size * crop_size + crop_offset;

        vec4 src = vec4(component(0, npos), component(1, npos), component(2, npos), 1.0f);
        vec4 dst = vec4(dot(rows[0], src), dot(rows[1], src), dot(rows[2], src), out_levels);
        if (in_plane_3 >= 0)
            dst.a = component(3, npos) * alpha_scale;
        dst = round(clamp(dst, 0.0f, float(out_levels))) * out_scale;

        vec4 res = vec4(0.0f);
        for (int c = 0; c < 4; c++) {
            int index = (out_plane[i] >> (4 * c)) & 15;
            if (index < 4)
                res[c] = dst[index];
        }
        imageStore(output_img[i], pos, res);
    }
}
