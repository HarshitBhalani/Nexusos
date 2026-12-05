import { ArrowDownOutlined, ArrowUpOutlined, SettingOutlined } from '@ant-design/icons';
import { Button, Checkbox, Divider, Flex, Popover } from 'antd';
import { moveColumn, setColumnVisible, type ColumnLayoutItem } from './columnLayout';

export interface ColumnSettingsProps {
  layout: readonly ColumnLayoutItem[];
  titles: Readonly<Record<string, string>>;
  fixed: ReadonlySet<string>;
  onChange: (layout: ColumnLayoutItem[]) => void;
  onReset: () => void;
  disabled?: boolean;
}

/** Show, hide and reorder columns. Saved per user with the table preferences. */
export function ColumnSettings({
  layout,
  titles,
  fixed,
  onChange,
  onReset,
  disabled = false,
}: ColumnSettingsProps) {
  const content = (
    <div style={{ width: 260 }}>
      <Flex vertical gap={2} role="list" aria-label="Columns">
        {layout.map((item, index) => {
          const title = titles[item.key] ?? item.key;
          return (
            <Flex key={item.key} align="center" justify="space-between" role="listitem">
              <Checkbox
                checked={item.visible}
                disabled={disabled || fixed.has(item.key)}
                onChange={(event) => {
                  onChange(setColumnVisible(layout, item.key, event.target.checked));
                }}
              >
                {title}
              </Checkbox>
              <Flex>
                <Button
                  type="text"
                  size="small"
                  aria-label={`Move ${title} up`}
                  icon={<ArrowUpOutlined />}
                  disabled={disabled || index === 0}
                  onClick={() => {
                    onChange(moveColumn(layout, item.key, -1));
                  }}
                />
                <Button
                  type="text"
                  size="small"
                  aria-label={`Move ${title} down`}
                  icon={<ArrowDownOutlined />}
                  disabled={disabled || index === layout.length - 1}
                  onClick={() => {
                    onChange(moveColumn(layout, item.key, 1));
                  }}
                />
              </Flex>
            </Flex>
          );
        })}
      </Flex>
      <Divider style={{ margin: '8px 0' }} />
      <Button block type="link" disabled={disabled} onClick={onReset}>
        Reset columns
      </Button>
    </div>
  );
  return (
    <Popover trigger="click" placement="bottomRight" title="Columns" content={content}>
      <Button icon={<SettingOutlined />} aria-label="Column settings" />
    </Popover>
  );
}
