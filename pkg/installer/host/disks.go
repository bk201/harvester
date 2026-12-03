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
	// Serial is the serial number, if the disk reports one.
	Serial string
	// Transport is how the disk is attached, for example sata, nvme or
	// usb; empty for virtual disks.
	Transport string
	// Rotational is true for spinning disks.
	Rotational bool
	// Partitions are the labels (or names) of the disk's partitions.
	Partitions []string
	// HasHarvester is true when the disk holds a Harvester installation.
	HasHarvester bool
}

// Kind is SSD, HDD or NVMe, from how the disk is attached and whether it
// spins; empty when unknown.
func (d Disk) Kind() string {
	switch {
	case d.Transport == "nvme":
		return "NVMe"
	case d.Transport == "" || d.Transport == "virtio":
		// Virtual disks report no transport or virtio, and their
		// rotational flag means nothing; do not guess.
		return ""
	case d.Rotational:
		return "HDD"
	default:
		return "SSD"
	}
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
	Tran     string   `json:"tran,omitempty"`
	Rota     flexBool `json:"rota,omitempty"`
	Children []Device `json:"children,omitempty"`
}

// flexBool reads a boolean that lsblk prints as true/false, or as "0"/"1"
// in older versions.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	switch strings.Trim(string(data), `"`) {
	case "true", "1":
		*b = true
	default:
		*b = false
	}
	return nil
}

// ListDisks returns the unique disks of the host and the ones that hold a
// Harvester installation, each sorted by name.
func ListDisks() (all, installed []Disk, err error) {
	output, err := RunCommand(exec.Command("/bin/sh", "-c", `lsblk -J -o NAME,SIZE,TYPE,WWN,SERIAL,LABEL,MODEL,TRAN,ROTA`))
	if err != nil {
		return nil, nil, err
	}
	return ParseDisks(output)
}

// ParseDisks parses the JSON output of
// `lsblk -J -o NAME,SIZE,TYPE,WWN,SERIAL,LABEL,MODEL,TRAN,ROTA` like ListDisks.
func ParseDisks(lsblkJSON []byte) (all, installed []Disk, err error) {
	resultMap, err := filterUniqueDisks(lsblkJSON)
	if err != nil {
		return nil, nil, err
	}

	for _, device := range resultMap {
		disk := Disk{
			Path:         "/dev/" + device.Name,
			Text:         fmt.Sprintf("%s %s", device.Name, device.Size),
			Model:        strings.TrimSpace(device.Model),
			Serial:       strings.TrimSpace(device.Serial),
			Transport:    device.Tran,
			Rotational:   bool(device.Rota),
			Partitions:   partitions(device),
			HasHarvester: deviceContainsCOSPartition(device),
		}
		all = append(all, disk)
		if disk.HasHarvester {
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

// partitions returns the labels, or else the names, of the partitions of
// a disk, also when they are under a multipath device.
func partitions(disk Device) []string {
	var parts []string
	for _, child := range disk.Children {
		switch child.DiskType {
		case MpathType:
			return partitions(child)
		case PartitionType:
			name := child.Label
			if name == "" {
				name = child.Name
			}
			parts = append(parts, name)
		}
	}
	return parts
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
