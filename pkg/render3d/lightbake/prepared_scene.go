package lightbake

import (
	"errors"
	"maps"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// CameraScene is a built scene prepared for several renders. Its renders share what [RenderCamera] does over for each: posing and displacing the meshes, decoding their textures and building the structure rays are traced through. On a device with ray queries that structure, the textures and the compiled shaders stay there between them, until a render uses another device or Close. It is experimental.
//
// A CameraScene is for one goroutine at a time.
type CameraScene struct {
	built  *scenemodel.Built
	caches *cameraCaches
	// scene is what built holds whatever the camera sees of it.
	scene *Scene
	kept  keptCamera
}

// PrepareCameraScene returns built ready to be rendered from any camera. The first render builds what the later ones share, so for a single one [RenderCamera] does as well. The caller closes the scene.
func PrepareCameraScene(built *scenemodel.Built) (*CameraScene, error) {
	if built == nil {
		return nil, errors.New("lightbake: nil built scene")
	}
	s := &CameraScene{caches: newCameraCaches()}
	// Pose and simulation write to the arrays of a mesh in place, which only a copy can tell.
	s.caches.vertices, s.caches.tangents = make(map[*math3d.Vec3]frozenArray[math3d.Vec3]), make(map[*math3d.Vec4]frozenArray[math3d.Vec4])
	if err := s.Update(built); err != nil {
		return nil, err
	}
	return s, nil
}

// Update takes in what built holds now, which must be called after a change to it and before the next render: transforms, poses, morphs, visibility, materials, lights and the environment. built may also be another scene, such as a copy of the last one with lights or an environment of its own. What the next render needs and has not changed since the last is not built again: lights and an environment alone cost next to nothing, while a mesh that moves or a material that changes has the structure for rays built anew, and keeps the textures.
//
// Beside the positions, normals and tangents of a mesh, the arrays of a mesh and the pixels of an image are told apart by where they are, so replace them instead of writing to them.
func (s *CameraScene) Update(built *scenemodel.Built) error {
	if built == nil {
		return errors.New("lightbake: nil built scene")
	}
	if s.caches == nil {
		return errors.New("lightbake: update of a closed camera scene")
	}
	s.caches.pose++
	scene, err := cameraSceneOfAnyView(built, s.caches)
	if err != nil {
		return err
	}
	s.built, s.scene = built, scene
	// Copies of arrays that no mesh has had for a while would pile up.
	maps.DeleteFunc(s.caches.vertices, func(_ *math3d.Vec3, f frozenArray[math3d.Vec3]) bool { return f.pose < s.caches.pose-1 })
	maps.DeleteFunc(s.caches.tangents, func(_ *math3d.Vec4, f frozenArray[math3d.Vec4]) bool { return f.pose < s.caches.pose-1 })
	return nil
}

// Render path-traces cam's view of the scene, and returns what [RenderCamera] returns for it. Every option may change from one render to the next; only IgnoreCulling, Hair and, for displaced meshes, Displacement, the image size and the camera itself make it prepare the meshes again. A Shutter poses the scene many times over, which is for RenderCamera alone.
func (s *CameraScene) Render(cam *scene3d.Camera, opts CameraRenderOptions) (*CameraImage, error) {
	if s.scene == nil {
		return nil, errors.New("lightbake: render of a closed camera scene")
	}
	if cam == nil {
		return nil, errors.New("lightbake: nil camera")
	}
	if opts.Shutter != nil {
		return nil, errors.New("lightbake: a prepared camera scene stands still; render a Shutter with RenderCamera")
	}
	if err := opts.checkLightGroups(s.built); err != nil {
		return nil, err
	}
	return s.render(cam, opts, &s.kept)
}

// Prepare has the device that opts names compile the shaders a Render of the scene as it is now with opts needs, and returns without an image. Under Vulkan it does not wait for them either: the driver, which can take seconds for each, compiles the shaders of several Prepare calls and of the next Render at the same time, and a Render waits only for its own. So before the first of several unlike pictures, such as one with the scene's lights and one without, prepare the later ones. With an Update between them, each Prepare takes in the scene of its time. Where no device traces opts' whole paths, Prepare does nothing.
func (s *CameraScene) Prepare(cam *scene3d.Camera, opts CameraRenderOptions) error {
	s.kept.device.preparing = true
	defer func() { s.kept.device.preparing = false }()
	_, err := s.Render(cam, opts)
	return err
}

func (s *CameraScene) render(cam *scene3d.Camera, opts CameraRenderOptions, kept *keptCamera) (*CameraImage, error) {
	scene := *s.scene
	// What follows is appended to a copy.
	scene.Meshes = scene.Meshes[:len(scene.Meshes):len(scene.Meshes)]
	if err := cameraTerrains(&scene, s.built, cam, s.caches); err != nil {
		return nil, err
	}
	if err := cameraBillboards(&scene, s.built, cam, opts.Panorama, opts.Hair != nil, s.caches); err != nil {
		return nil, err
	}
	if opts.Volumes != nil {
		scene.volumes = cameraVolumes(s.built)
	}
	opts.addFog(&scene, s.built)
	return renderKeptCamera(&scene, cam, opts, kept)
}

// Close lets go of everything the scene holds, on a device too, so call it before the device's own. It may be called twice.
func (s *CameraScene) Close() {
	s.kept.device.close()
	*s = CameraScene{}
}
