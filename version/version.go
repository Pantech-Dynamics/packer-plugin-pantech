// Package version holds the plugin's version.
package version

import "github.com/hashicorp/packer-plugin-sdk/version"

var (
	// Version is the main version number, set at release time with ldflags.
	Version = "0.1.0"

	// VersionPrerelease is a pre-release marker for the version. Release
	// builds set it to "" with ldflags.
	VersionPrerelease = "dev"

	// VersionMetadata is metadata about this particular build.
	VersionMetadata = ""

	// PluginVersion is used by the plugin set to describe the plugin.
	PluginVersion = version.NewPluginVersion(Version, VersionPrerelease, VersionMetadata)
)
