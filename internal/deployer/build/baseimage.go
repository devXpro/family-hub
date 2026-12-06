package build

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// baseChecker reads the ONBUILD triggers of a base image; *registry is one.
type baseChecker interface {
	OnBuild(ctx context.Context, image string) ([]string, error)
}

// baseImages returns the images the stages of a Dockerfile start FROM, in order and once each: not scratch, not an
// earlier stage. A FROM that names its image through a variable cannot be checked before the build, so it comes
// back as a problem instead.
func baseImages(df dockerfile) ([]string, []deployapi.Problem) {
	stages := map[string]bool{}
	var images []string
	var ps []deployapi.Problem
	for _, in := range df.instrs {
		if in.cmd != "FROM" {
			continue
		}
		words := strings.Fields(in.rest)
		if len(words) == 0 {
			continue // BuildKit refuses it
		}
		image := words[0]
		switch {
		case strings.Contains(image, "$"):
			ps = append(ps, deployapi.Problem{Code: "build.base", Fatal: true, Message: fmt.Sprintf(
				"line %d: FROM names its image through a variable; name it literally, so the deployer can check it "+
					"for ONBUILD triggers", in.line)})
		case strings.EqualFold(image, "scratch"), stages[strings.ToLower(image)]:
		case !slices.Contains(images, image):
			images = append(images, image)
		}
		if len(words) >= 3 && strings.EqualFold(words[1], "AS") {
			stages[strings.ToLower(words[2])] = true
		}
	}
	return images, ps
}

// checkBaseImages refuses base images with ONBUILD triggers: BuildKit runs them as steps
// of the module's own build, where no static check sees them. The module builder contains what they could do; this
// keeps them out of the build altogether. An image that cannot be read is an error: the build would fail on it too.
func (b *Builder) checkBaseImages(ctx context.Context, data []byte) ([]deployapi.Problem, error) {
	images, ps := baseImages(parseDockerfile(data))
	for _, image := range images {
		triggers, err := b.bases.OnBuild(ctx, image)
		if err != nil {
			return nil, fmt.Errorf("the base image %s cannot be checked for ONBUILD triggers: %w", image, err)
		}
		if len(triggers) > 0 {
			shown := triggers
			if len(shown) > 2 {
				shown = append(slices.Clip(shown[:2]), fmt.Sprintf("%d more platforms", len(triggers)-2))
			}
			ps = append(ps, deployapi.Problem{Code: "build.base", Fatal: true, Message: fmt.Sprintf(
				"the base image %s has ONBUILD triggers (%s); build FROM an image without them", image,
				strings.Join(shown, "; "))})
		}
	}
	return ps, nil
}
