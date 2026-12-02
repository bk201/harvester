package host

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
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
	Children []Device `json:"children,omitempty"`
}

// ListDisks returns the unique disks of the host and the ones that hold a
// Harvester installation, each sorted by name.
func ListDisks() (all, installed []Disk, err error) {
	output, err := RunCommand(exec.Command("/bin/sh", "-c", `lsblk -J -o NAME,SIZE,TYPE,WWN,SERIAL,LABEL`))
	if err != nil {
		return nil, nil, err
	}
	return ParseDisks(output)
}

// ParseDisks parses the JSON output of
// `lsblk -J -o NAME,SIZE,TYPE,WWN,SERIAL,LABEL` like ListDisks.
func ParseDisks(lsblkJSON []byte) (all, installed []Disk, err error) {
	resultMap, err := filterUniqueDisks(lsblkJSON)
	if err != nil {
		return nil, nil, err
	}

	disks := make([]string, 0, len(resultMap))
	hvstInstalledDisks := make([]string, 0)
	for _, device := range resultMap {
		disks = append(disks, generateDiskEntry(device))
		if deviceContainsCOSPartition(device) {
			hvstInstalledDisks = append(hvstInstalledDisks, generateDiskEntry(device))
		}
	}

	// ordered result makes the stable item list on the downstream DropDown widget
	sort.Strings(disks)
	sort.Strings(hvstInstalledDisks)

	return diskEntries(disks), diskEntries(hvstInstalledDisks), nil
}

func generateDiskEntry(d Device) string {
	return fmt.Sprintf("%s %s", d.Name, d.Size)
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

func diskEntries(lines []string) []Disk {
	var disks []Disk
	for _, line := range lines {
		splits := strings.SplitN(line, " ", 2)
		if len(splits) == 2 {
			disks = append(disks, Disk{
				Path: "/dev/" + splits[0],
				Text: line,
			})
		}
	}
	return disks
}
