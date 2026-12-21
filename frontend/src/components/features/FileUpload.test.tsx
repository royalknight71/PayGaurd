import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { FileUpload } from './FileUpload';

describe('FileUpload', () => {
  it('opens the hidden CSV-only picker from the accessible button and allows reselecting a file', async () => {
    const user = userEvent.setup();
    const onUpload = vi.fn().mockResolvedValue(undefined);
    render(<FileUpload uploading={false} onUpload={onUpload} />);

    const input = screen.getByLabelText('Choose CSV file') as HTMLInputElement;
    expect(input).toHaveClass('hidden');
    expect(input).toHaveAttribute('accept', '.csv,text/csv');

    const pickerClick = vi.spyOn(input, 'click');
    await user.click(screen.getByRole('button', { name: 'Choose CSV File' }));
    expect(pickerClick).toHaveBeenCalledOnce();

    const file = new File(['external_transaction_id\nTX-1'], 'transactions.csv', {
      type: 'text/csv',
    });
    fireEvent.change(input, { target: { files: [file] } });
    expect(screen.getByText('transactions.csv')).toBeInTheDocument();
    expect(input.value).toBe('');

    fireEvent.change(input, { target: { files: [file] } });
    expect(screen.getByText('transactions.csv')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Upload CSV' }));
    expect(onUpload).toHaveBeenCalledWith(file);
  });
});
