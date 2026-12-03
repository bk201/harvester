package host

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

const (
	diskType           = "disk"
	PartitionType      = "part"
	MpathType          = "mpath"
	CosDiskLabelPrefix = "COS_OEM"
)

// Disk is a disk that the installer can use.
type Disk struct {
	// Path is the device path, for example /dev/sda.
	Path string
	// Text is the name and size, for example "sda 500G".
	Text string
	// Model is the disk model, if the disk reports one.
	Model string
}

// internal objects to parse lsblk output
type BlockDevices struct {
	Disks []Device `json:"blockdevices"`
}

type Device struct {
	Name     string   `json:"name"`
	Size     string   `json:"size"`
	DiskType string   `json:"type"`
	WWN      string   `json:"wwn,omitempty"`
	Serial   string   `json:"serial,omitempty"`
	Label    string   `json:"label,omitempty"`
	Model    string   `json:"model,omitempty"`
	Children []Device `json:"children,omitempty"`
}

// ListDisks returns the unique disks of the host and the ones that hold a
// Harvester installation, each sorted by name.
func ListDisks() (all, installed []Disk, err error) {
	output, err := RunCommand(exec.Command("/bin/sh", "-c", `lsblk -J -o NAME,SIZE,TYPE,WWN,SERIAL,LABEL,MODEL`))
	if err != nil {
		return nil, nil, err
	}
	return ParseDisks(output)
}

// ParseDisks parses the JSON output of
// `lsblk -J -o NAME,SIZE,TYPE,WWN,SERIAL,LABEL,MODEL` like ListDisks.
func ParseDisks(lsblkJSON []byte) (all, installed []Disk, err error) {
	resultMap, err := filterUniqueDisks(lsblkJSON)
	if err != nil {
		return nil, nil, err
	}

	for _, device := range resultMap {
		disk := Disk{
			Path:  "/dev/" + device.Name,
			Text:  fmt.Sprintf("%s %s", device.Name, device.Size),
			Model: strings.TrimSpace(device.Model),
		}
		all = append(all, disk)
		if deviceContainsCOSPartition(device) {
			installed = append(installed, disk)
		}
	}

	// Sorted by name, so the choices keep their order.
	byPath := func(a, b Disk) int { return strings.Compare(a.Path, b.Path) }
	slices.SortFunc(all, byPath)
	slices.SortFunc(installed, byPath)
	return all, installed, nil
}

// filterUniqueDisks will dedup results of disk output to generate a map[disName]Device of unique devices
func filterUniqueDisks(output []byte) (map[string]Device, error) {
	disks := &BlockDevices{}
	err := json.Unmarshal(output, disks)
	if err != nil {
		return nil, fmt.Errorf("error unmarshalling lsblk json output: %v", err)
	}
	// identify devices which may be unique
	dedupMap := make(map[string]Device)
	for _, disk := range disks.Disks {
		if disk.DiskType == diskType {
			// no serial or wwn info present
			// add to list of disks
			if disk.WWN == "" && disk.Serial == "" {
				dedupMap[disk.Name] = disk
				continue
			}

			if disk.Serial != "" {
				_, ok := dedupMap[disk.Serial]
				if !ok {
					dedupMap[disk.Serial] = disk
				}
			}

			// disks may have same serial number but different wwn when used with a raid array
			// as evident in test data from a host with a raid array
			// in this case if serial number is same, we still check for unique wwn
			if disk.WWN != "" {
				_, ok := dedupMap[disk.WWN]
				if !ok {
					dedupMap[disk.WWN] = disk
				}
				continue
			}
		}
	}
	// devices may appear twice in the map when both serial number and wwn info is present
	// we need to ensure only unique names are shown in the console
	resultMap := make(map[string]Device)
	for _, v := range dedupMap {
		resultMap[v.Name] = v
	}
	return resultMap, nil
}

func deviceContainsCOSPartition(disk Device) bool {
	for _, partition := range disk.Children {
		if partition.DiskType == MpathType {
			return deviceContainsCOSPartition(partition)
		}
		if partition.DiskType == PartitionType && partition.Label == CosDiskLabelPrefix {
			return true
		}
	}
	return false
}
