import type { Dispatch, SetStateAction } from "react";

import { useEffect, useState } from "react";

import { Button } from "@/shadcn-bridge/heroui/button";
import { Checkbox } from "@/shadcn-bridge/heroui/checkbox";
import {
  Modal,
  ModalContent,
  ModalHeader,
  ModalBody,
  ModalFooter,
} from "@/shadcn-bridge/heroui/modal";
import { Node } from "@/pages/node/types";

export interface RollbackNodeModalProps {
  confirmRollback: () => Promise<void>;
  nodeToRollback: Node | null;
  rollbackModalOpen: boolean;
  setRollbackModalOpen: Dispatch<SetStateAction<boolean>>;
}

/** Confirm rolling a node's agent back to the previous version. */
export function RollbackNodeModal({
  confirmRollback,
  nodeToRollback,
  rollbackModalOpen,
  setRollbackModalOpen,
}: RollbackNodeModalProps) {
  return (
    <Modal
      classNames={{
        base: "!w-[calc(100%-32px)] !mx-auto sm:!w-full overflow-hidden",
      }}
      isOpen={rollbackModalOpen}
      placement="center"
      scrollBehavior="inside"
      size="2xl"
      onOpenChange={setRollbackModalOpen}
    >
      <ModalContent>
        {(onClose) => (
          <>
            <ModalHeader className="flex flex-col gap-1">
              <h2 className="text-xl font-bold">确认回退</h2>
            </ModalHeader>
            <ModalBody>
              <p>
                确定要将服务器{" "}
                <strong>&quot;{nodeToRollback?.name}&quot;</strong>{" "}
                回退到上一个版本吗？
              </p>
              <p className="text-small text-default-500">
                服务器将执行版本回退并自动重启，期间会导致服务器短暂离线。
              </p>
            </ModalBody>
            <ModalFooter>
              <Button variant="light" onPress={onClose}>
                取消
              </Button>
              <Button color="secondary" onPress={confirmRollback}>
                回退
              </Button>
            </ModalFooter>
          </>
        )}
      </ModalContent>
    </Modal>
  );
}

/** Each delete dialog opens with remote uninstall disabled. */
function useUninstallChoice(open: boolean) {
  const [uninstall, setUninstall] = useState(false);

  useEffect(() => {
    if (open) setUninstall(false);
  }, [open]);

  return [uninstall, setUninstall] as const;
}

function UninstallAgentOption({
  isSelected,
  onValueChange,
}: {
  isSelected: boolean;
  onValueChange: (value: boolean) => void;
}) {
  return (
    <div className="space-y-1 border-y border-divider py-2.5">
      <Checkbox
        isDisabled
        isSelected={isSelected}
        size="sm"
        onValueChange={onValueChange}
      >
        同时卸载服务器上的 agent（面板已禁用）
      </Checkbox>
      <p className="pl-6 text-xs text-default-500">
        为保护未上报的流量数据和设备身份，面板不发送远程卸载命令。请先核对并保全数据，再人工处理服务器；已经发出的命令不能撤回。
      </p>
    </div>
  );
}

export interface DeleteNodeModalProps {
  confirmDelete: (uninstall: boolean) => Promise<void>;
  deleteLoading: boolean;
  deleteModalOpen: boolean;
  nodeToDelete: Node | null;
  setDeleteModalOpen: Dispatch<SetStateAction<boolean>>;
}

/** Confirm deleting one node. */
export function DeleteNodeModal({
  confirmDelete,
  deleteLoading,
  deleteModalOpen,
  nodeToDelete,
  setDeleteModalOpen,
}: DeleteNodeModalProps) {
  const [uninstall, setUninstall] = useUninstallChoice(deleteModalOpen);

  return (
    <Modal
      classNames={{
        base: "!w-[calc(100%-32px)] !mx-auto sm:!w-full overflow-hidden",
      }}
      isOpen={deleteModalOpen}
      placement="center"
      scrollBehavior="inside"
      size="2xl"
      onOpenChange={setDeleteModalOpen}
    >
      <ModalContent>
        {(onClose) => (
          <>
            <ModalHeader className="flex flex-col gap-1">
              <h2 className="text-xl font-bold">确认删除</h2>
            </ModalHeader>
            <ModalBody>
              <p>
                确定要删除服务器{" "}
                <strong>&quot;{nodeToDelete?.name}&quot;</strong> 吗？
              </p>
              <p className="text-small text-default-500">
                此操作不可恢复，请谨慎操作。
              </p>
              <UninstallAgentOption
                isSelected={uninstall}
                onValueChange={setUninstall}
              />
            </ModalBody>
            <ModalFooter>
              <Button variant="light" onPress={onClose}>
                取消
              </Button>
              <Button
                color="danger"
                isLoading={deleteLoading}
                onPress={() => void confirmDelete(uninstall)}
              >
                {deleteLoading ? "删除中..." : "删除"}
              </Button>
            </ModalFooter>
          </>
        )}
      </ModalContent>
    </Modal>
  );
}

export interface BatchDeleteNodesModalProps {
  batchDeleteModalOpen: boolean;
  batchLoading: boolean;
  handleBatchDelete: (uninstall: boolean) => Promise<void>;
  selectedIds: Set<number>;
  setBatchDeleteModalOpen: Dispatch<SetStateAction<boolean>>;
}

/** Confirm deleting the selected nodes. */
export function BatchDeleteNodesModal({
  batchDeleteModalOpen,
  batchLoading,
  handleBatchDelete,
  selectedIds,
  setBatchDeleteModalOpen,
}: BatchDeleteNodesModalProps) {
  const [uninstall, setUninstall] = useUninstallChoice(batchDeleteModalOpen);

  return (
    <Modal
      classNames={{
        base: "!w-[calc(100%-32px)] !mx-auto sm:!w-full overflow-hidden",
      }}
      isOpen={batchDeleteModalOpen}
      placement="center"
      scrollBehavior="inside"
      size="md"
      onOpenChange={setBatchDeleteModalOpen}
    >
      <ModalContent>
        {(onClose) => (
          <>
            <ModalHeader className="flex flex-col gap-1">
              <h2 className="text-xl font-bold">确认删除</h2>
            </ModalHeader>
            <ModalBody>
              <p>
                确定要删除选中的 <strong>{selectedIds.size}</strong>{" "}
                个服务器吗？
              </p>
              <p className="text-small text-default-500">
                此操作不可恢复，请谨慎操作。
              </p>
              <UninstallAgentOption
                isSelected={uninstall}
                onValueChange={setUninstall}
              />
            </ModalBody>
            <ModalFooter>
              <Button variant="light" onPress={onClose}>
                取消
              </Button>
              <Button
                color="danger"
                isLoading={batchLoading}
                onPress={() => void handleBatchDelete(uninstall)}
              >
                {batchLoading ? "删除中..." : "删除"}
              </Button>
            </ModalFooter>
          </>
        )}
      </ModalContent>
    </Modal>
  );
}
