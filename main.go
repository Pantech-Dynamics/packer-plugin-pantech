// Command packer-plugin-pantech is the Packer plugin for Pantech.
package main

import (
	"fmt"
	"os"

	"github.com/hashicorp/packer-plugin-sdk/plugin"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/builder/pantech"
	"github.com/Pantech-Dynamics/packer-plugin-pantech/datasource/image"
	"github.com/Pantech-Dynamics/packer-plugin-pantech/version"
)

func main() {
	pps := plugin.NewSet()
	pps.RegisterBuilder(plugin.DEFAULT_NAME, new(pantech.Builder))
	pps.RegisterDatasource("image", new(image.Datasource))
	pps.SetVersion(version.PluginVersion)
	if err := pps.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}
