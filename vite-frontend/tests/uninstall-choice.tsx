import React, { useState } from "react";
import { createRoot } from "react-dom/client";
import { BatchDeleteNodesModal, DeleteNodeModal } from "../src/pages/node/confirm-modals";

const submitted: Array<[string, boolean]> = [];
function Fixture() {
  const [single, setSingle] = useState(false);
  const [batch, setBatch] = useState(false);
  return <>
    <button id="single" onClick={() => setSingle(true)}>single</button>
    <button id="batch" onClick={() => setBatch(true)}>batch</button>
    <DeleteNodeModal deleteModalOpen={single} setDeleteModalOpen={setSingle} deleteLoading={false} nodeToDelete={null} confirmDelete={async (value) => { submitted.push(["single", value]); setSingle(false); }} />
    <BatchDeleteNodesModal batchDeleteModalOpen={batch} setBatchDeleteModalOpen={setBatch} batchLoading={false} selectedIds={new Set([1])} handleBatchDelete={async (value) => { submitted.push(["batch", value]); setBatch(false); }} />
  </>;
}
createRoot(document.getElementById("root")!).render(<Fixture />);
(window as any).runUninstallChoiceTest = async () => {
  const wait = () => new Promise(resolve => setTimeout(resolve, 200));
  for (const kind of ["single", "batch"]) {
    for (const selected of [false, false]) {
      (document.getElementById(kind) as HTMLButtonElement).click(); await wait();
      const dialog = document.querySelector('[role="dialog"]')!;
      const checkbox = dialog.querySelector('[role="checkbox"]') as HTMLElement;
      if (!checkbox || checkbox.getAttribute('data-state') !== 'unchecked') throw Error(`${kind}: not initially unchecked`);
      if (checkbox.getAttribute('aria-disabled') !== 'true' && !(checkbox as HTMLButtonElement).disabled) throw Error(`${kind}: uninstall control not disabled`);
      checkbox.click(); await wait();
      if (checkbox.getAttribute('data-state') !== 'unchecked') throw Error(`${kind}: disabled control changed`);
      const button = [...dialog.querySelectorAll('button')].find(b => b.textContent?.trim() === '删除');
      if (!button) throw Error(`${kind}: delete missing`);
      button.click(); await wait();
      const result = submitted.at(-1);
      if (!result || result[0] !== kind || result[1] !== selected) throw Error(`${kind}: submitted ${result}`);
    }
  }
  return 'single and batch remote uninstall disabled: PASS';
};
