package rag

import (
	"testing"
	"unicode/utf8"
)

func TestChunkerWithRealData(t *testing.T) {
	// Exact DocItems from the markdown-scratch file, lines 355-384.
	items := []DocItem{
		{Page: 7, Heading: "7.5 Context Switches", Text: "Whenthe LP transitions into the TDX Module through the SEAMCALL instruction, the information stored in the SEAM Transfer VMCS is loaded onto the processor. Therefore, the FS_BASE and GS_BASE now point to the sysinfo_table and the local data region of the TDX Module, respectively. The CR3 register points to the TDX Module's page table, thereby switching Memory Management Unit (MMU) to operate in the TDX Module's linear address space. The TDX Module starts to handle the SEAMCALL and dispatch it to corresponding interface functions."},
		{Page: 7, Heading: "7.5 Context Switches", Text: `TD ↔ TDX Module. In traditional virtualization, the hypervisor handles VM exits, which are controlled by the VM's Transfer VMCS . Each VMCS is associated with one virtual CPU and stores the virtual CPU state for recovering the guest execution in the next VM resume. However, this operation leaks the virtual CPU state as VMCS is visible to hypervisors. In TDX, synchronous TDCALLs or asynchronous TD exits are designed to trap into the TDX Module. This is controlled by the TD Transfer VMCS , which is set up when a virtual CPU of a TD is created and is stored in the TD's TDVPS. The TDVPS is encrypted with the TD's private key (§7.4). Therefore, the TD Transfer VMCS is inaccessible to untrusted hypervisors. When a TD calls a TDCALL or triggers a TD exit, the LP loads the state of the TDX Module stored in the TD Transfer VMCS to switch context.`},
		{Page: 7, Heading: "7.5 Context Switches", Text: "In TDX, certain TD exits cannot be fully handled by the TDX Module and instead require a hypervisor to emulate certain operations, such as port I/O, HLT , CPUID , and more. However, traditional hypervisors have access to the entire"},
		{Page: 8, Heading: "7.5 Context Switches", Text: "virtual CPU states and memory, exposing more information than necessary to handle these exits. TDX addresses this issue by introducing a new mechanism for handling TD exits. All TD exits first trap into the TDX Module, which injects a Virtualization Exception (VE) into the TD to handle the exit. The TD's guest kernel includes a corresponding VE handler that prepares a minimized set of parameters and invokes a TDCALL to re-enter the TDX Module. At this point, the TDX Module can safely ask the hypervisor to handle the requests with minimal exposure of sensitive information."},
		{Page: 8, Heading: "7.6 Keyholes", Text: "All memory buffers passed through SEAMCALLs use their physical addresses as references. The TDX Module must map these buffers into its own linear address space to access them. This mapping process is facilitated by the keyhole and keyhole-edit regions, which serve as temporary 'leases' of linear addresses."},
		{Page: 8, Heading: "7.6 Keyholes", Text: "The keyhole region is a reserved linear address range specifically for address mapping. The region is comprised of an array of keyholes . This array is further divided into 128keyhole segments, with each segment assigned to one LP. The TDX Module organizes free keyholes in an LRU list when setting up per-LP data structures. Each keyhole corresponds to a 4 KB aligned linear address and links to a physical memory page. Since multiple memory buffers can exist within the same memory page, each keyhole maintains a reference count to track the number of referenced buffers in the page."},
		{Page: 8, Heading: "7.6 Keyholes", Text: "When the TDX Module is installed by the P-SEAM Loader, all the linear addresses of keyholes are mapped to an empty physical address. This is achieved by setting all the leaf-level page table entries (PTEs) for the keyhole region in the TDX Module's page table to zero. Simultaneously, the physical addresses of the corresponding PTEs for the keyholes are mapped to the keyhole-edit region. This enables the TDX Module to locate and modify the keyhole 's address mappings in its page table during runtime."},
		{Page: 8, Heading: "7.6 Keyholes", Text: "When processing a SEAMCALL that refers to an external memory buffer with a physical address, the TDX Module checks if the buffer's memory page is already mapped by a keyhole . If so, it increments the keyhole 's reference count and returns the mapped linear address. If not, it selects a free keyhole from the LRU list and maps the linear address of this keyhole to the page table by updating the corresponding PTE referenced in the keyhole-edit region. Once the buffer is mapped, the TDX Module can access it using the keyhole 's linear address. At the end of each SEAMCALL , the reference counts of corresponding keyholes decrement, and any non-referenced keyholes return to the LRU list."},
		{Page: 8, Heading: "7.7 Physical Memory Management", Text: "The TDX Module manages physical memory by using a set of Trust Domain Memory Regions (TDMRs) and their control structures, Physical Address Metadata Tables (PAMTs). TDMRs are constructed by the hypervisor based on a list of Convertible Memory Regions (CMRs), which are the memory regions that can be used for TD's private memory or metadata. These regions are subject to MKTME encryption and TDX memory integrity protection. This list of CMRs is prepared by the UEFI/BIOS."},
		{Page: 8, Heading: "7.7 Physical Memory Management", Text: "Each TDMR is a single range of physical memory that is 1 GB aligned and has a size that is an integral multiple of 1 GB, but does not necessarily need to be a power of two. Two TDMRs cannot overlap. A TDMR may contain reserved areas that cannot be used by the TDX Module. A reserved area is an array of 4 KB aligned memory pages (each page is 4 KB). Memory in a TDMR, except for the reserved areas, must be convertible. It should be noted that TDMR configuration is managed by software without using hardware range registers."},
	}

	chunks := RecursiveChunk(items)

	if len(chunks) == 0 {
		t.Fatalf("expected at least one chunk, got 0")
	}

	for i, c := range chunks {
		runes := utf8.RuneCountInString(c.Text)
		t.Logf("chunk %d: runes=%d page=%d heading=%q text=%.80s...",
			i, runes, c.Page, c.Heading, c.Text)

		if runes > chunkMaxSize {
			t.Errorf("chunk %d: %d runes exceeds chunkMaxSize %d", i, runes, chunkMaxSize)
		}
	}
}
