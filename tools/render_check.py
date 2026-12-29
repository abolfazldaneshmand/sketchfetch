import bpy
import sys
import math
from mathutils import Vector

argv = sys.argv[sys.argv.index("--") + 1:]
glb = argv[0]
out = argv[1]
res_x = int(argv[2]) if len(argv) > 2 else 1200
res_y = int(argv[3]) if len(argv) > 3 else 800
view = argv[4] if len(argv) > 4 else "iso"

bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.import_scene.gltf(filepath=glb)

# Hide sky/environment domes (typically the HDRI matcap material) so the
# actual model is visible from outside.
for obj in bpy.context.scene.objects:
    if obj.type != 'MESH':
        continue
    for slot in obj.material_slots:
        if slot.material and any(tag in slot.material.name.lower() for tag in ('hdri', 'sky', 'background')):
            obj.hide_render = True
            break

mins = Vector((1e30, 1e30, 1e30))
maxs = Vector((-1e30, -1e30, -1e30))
mesh_count = 0
tri_count = 0
for obj in bpy.context.scene.objects:
    if obj.type != 'MESH':
        continue
    mesh_count += 1
    tri_count += sum(max(0, len(p.vertices) - 2) for p in obj.data.polygons)
    for corner in obj.bound_box:
        w = obj.matrix_world @ Vector(corner)
        for i in range(3):
            mins[i] = min(mins[i], w[i])
            maxs[i] = max(maxs[i], w[i])

center = (mins + maxs) / 2
size = maxs - mins
diag = max(size.length, 1e-3)
print("RENDER_CHECK meshes=%d tris=%d bounds_min=%s bounds_max=%s" % (mesh_count, tri_count, tuple(round(v, 3) for v in mins), tuple(round(v, 3) for v in maxs)))

cam_data = bpy.data.cameras.new("Cam")
cam = bpy.data.objects.new("Cam", cam_data)
bpy.context.scene.collection.objects.link(cam)

if view == "top":
    cam.location = center + Vector((0, -diag * 0.01, diag * 1.2))
elif view == "front":
    cam.location = center + Vector((0, -diag * 1.2, diag * 0.2))
elif view == "side":
    cam.location = center + Vector((diag * 1.2, 0, diag * 0.2))
else:
    cam.location = center + Vector((diag * 0.75, -diag * 0.95, diag * 0.65))

direction = center - cam.location
cam.rotation_euler = direction.to_track_quat('-Z', 'Y').to_euler()
cam_data.clip_start = diag * 0.001
cam_data.clip_end = diag * 20
cam_data.lens = 40
bpy.context.scene.camera = cam

scene = bpy.context.scene
scene.render.engine = 'BLENDER_WORKBENCH'
shading = scene.display.shading
shading.light = 'STUDIO'
shading.color_type = 'TEXTURE'
shading.show_shadows = False
shading.show_cavity = True
shading.show_object_outline = False
scene.display.render_aa = '8'
scene.render.resolution_x = res_x
scene.render.resolution_y = res_y
scene.render.filepath = out
scene.render.image_settings.file_format = 'PNG'
bpy.ops.render.render(write_still=True)
print("RENDER_CHECK wrote", out)
